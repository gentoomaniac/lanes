package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/rs/zerolog/log"
)

// The unsubscribe link of the mail copies, see "Unsubscribe" in docs/design.md. Its token is the
// only authority of the request: no login, no cookie and no CSRF header, as a mail client's
// one-click POST (RFC 8058) sends none of them.

const (
	settingMailLinkKey = "mail_link_key"
	mailLinkKeyBytes   = 32
	uuidBytes          = 16

	// unsubscribesPerAddressPerHour is generous: mailbox providers send the one-click requests of
	// many people from the same few addresses.
	unsubscribesPerAddressPerHour = 120

	unsubscribePagePath = "/unsubscribe"
)

// unsubscribeScope is what one kind of mail lets its link switch off. The scopes sign their tokens
// with their own version byte and purpose, and each route accepts only its own version, so that
// a link of the digests cannot switch off the summary and the reverse. The first byte of every
// token also lets the format change without breaking the links in mails that were already sent.
type unsubscribeScope struct {
	version byte
	purpose string
	// apiPath is the route of the link in the mail; pageScope is what the app page gets in its
	// "scope" parameter to say what it turns off ("" for the mail copies).
	apiPath   string
	pageScope string
	// column is the switch of users that the link turns off.
	column string
}

var (
	copiesUnsubscribe = unsubscribeScope{
		version: 0x01, purpose: "unsubscribe", apiPath: "/api/notification-mail/unsubscribe", column: "mail_notifications",
	}
	summaryUnsubscribe = unsubscribeScope{
		version: 0x02, purpose: "unsubscribe-summary", apiPath: "/api/notification-mail/unsubscribe-summary",
		pageScope: "summary", column: "daily_summary",
	}
)

var errInvalidUnsubscribeLink = badRequest("this unsubscribe link is not valid")

func (s *Server) registerNotificationMailLinkRoutes() {
	for _, scope := range []unsubscribeScope{copiesUnsubscribe, summaryUnsubscribe} {
		s.routeLinkToken("GET "+scope.apiPath, s.redirectToUnsubscribePage(scope))
		s.routeLinkToken("POST "+scope.apiPath, s.unsubscribe(scope))
	}
}

// unsubscribeHeaders are the headers of a mail that carries the unsubscribe link at unsubscribeURL:
// the one-click unsubscribe of RFC 8058 that mailbox providers show as a button, and the marks of
// a mail no person wrote.
func unsubscribeHeaders(unsubscribeURL string) map[string]string {
	return map[string]string{
		"List-Unsubscribe":      "<" + unsubscribeURL + ">",
		"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
		"Auto-Submitted":        "auto-generated",
		"Precedence":            "bulk",
	}
}

// pageURL is the app page with the button for the token, as a path.
func (scope unsubscribeScope) pageURL(token string) string {
	pageURL := unsubscribePagePath + "?token=" + url.QueryEscape(token)
	if scope.pageScope != "" {
		pageURL += "&scope=" + scope.pageScope
	}
	return pageURL
}

// routeLinkToken registers an endpoint whose request carries its authority in the address, which
// no cookie or login helps or hurts. It does not go through serve: a request that also has a cookie
// is not treated as that user's session, and no CSRF header is asked for. What it keeps of
// wrap is the body limit and timeout, the request log, the client address and the access log;
// it adds a limit per client address.
func (s *Server) routeLinkToken(pattern string, h func(w http.ResponseWriter, r *http.Request) error) {
	s.handle(pattern, true, withRequestLog(&log.Logger, s.metrics, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		address := s.clientIP(r)
		r = r.WithContext(withClientAddress(withAccessLog(r.Context()), address))
		r.Body = limitedBody(w, r, maxBodyBytes, s.bodyReadTimeout)
		if !s.unsubscribeByIP.allow(address, 1) {
			writeError(w, r, errTooManyRequests)
			return
		}
		if err := h(w, r); err != nil {
			writeError(w, r, err)
		}
	}))
}

// mailLinkKey returns the key that signs the links of mails, creating it on first use. Like
// trello_token_key it is not a setting of settingDefs: no API shows it, and two servers racing to
// create it end up with the same stored key, the first insert's.
func (s *Server) mailLinkKey(ctx context.Context) ([]byte, error) {
	encoded, err := getSetting(ctx, s.db, settingMailLinkKey, "")
	if err != nil {
		return nil, err
	}
	if encoded == "" {
		fresh := make([]byte, mailLinkKeyBytes)
		if _, err := rand.Read(fresh); err != nil {
			return nil, err
		}
		raw, err := json.Marshal(base64.StdEncoding.EncodeToString(fresh))
		if err != nil {
			return nil, err
		}
		if _, err := s.db.Exec(ctx, `INSERT INTO server_settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO NOTHING`,
			settingMailLinkKey, raw); err != nil {
			return nil, err
		}
		if encoded, err = getSetting(ctx, s.db, settingMailLinkKey, ""); err != nil {
			return nil, err
		}
	}
	return base64.StdEncoding.DecodeString(encoded)
}

// signature signs the user and the address the mail goes to, so that a token neither works for
// another user nor survives a change of the confirmed address.
func (scope unsubscribeScope) signature(key []byte, userID [uuidBytes]byte, address string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte{scope.version})
	mac.Write([]byte(scope.purpose))
	mac.Write(userID[:])
	mac.Write([]byte(address))
	return mac.Sum(nil)
}

// newUnsubscribeToken is the token in the mails of the user that go to address.
func newUnsubscribeToken(scope unsubscribeScope, key []byte, userID, address string) (string, error) {
	var id pgtype.UUID
	if err := id.Scan(userID); err != nil {
		return "", err
	}
	token := append([]byte{scope.version}, id.Bytes[:]...)
	token = append(token, scope.signature(key, id.Bytes, address)...)
	return base64.RawURLEncoding.EncodeToString(token), nil
}

// userOfUnsubscribeToken returns the user a token of the scope was made for and whose confirmed
// address it was made for, or false for anything else. A token of another scope is refused
// before any signature is computed.
func (s *Server) userOfUnsubscribeToken(ctx context.Context, scope unsubscribeScope, token string) (string, bool, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != 1+uuidBytes+sha256.Size || decoded[0] != scope.version {
		return "", false, nil
	}
	id := pgtype.UUID{Bytes: [uuidBytes]byte(decoded[1 : 1+uuidBytes]), Valid: true}
	userID := id.String()
	var address *string
	err = s.db.QueryRow(ctx, `SELECT notification_mail_confirmed_email FROM users WHERE id = $1`, userID).Scan(&address)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && address == nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	key, err := s.mailLinkKey(ctx)
	if err != nil {
		return "", false, err
	}
	return userID, hmac.Equal(decoded[1+uuidBytes:], scope.signature(key, id.Bytes, *address)), nil
}

// redirectToUnsubscribePage answers the GET of a link in a mail with the app page that has the
// button. The GET changes nothing, so that a scanner following the links of a mail unsubscribes
// nobody.
func (s *Server) redirectToUnsubscribePage(scope unsubscribeScope) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		http.Redirect(w, r, scope.pageURL(r.URL.Query().Get("token")), http.StatusSeeOther)
		return nil
	}
}

// unsubscribe turns off the switch of the scope for the token's user. It does nothing else.
func (s *Server) unsubscribe(scope unsubscribeScope) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		userID, isValid, err := s.userOfUnsubscribeToken(r.Context(), scope, r.URL.Query().Get("token"))
		if err != nil {
			return err
		}
		if !isValid {
			return errInvalidUnsubscribeLink
		}
		if _, err := s.db.Exec(r.Context(), `UPDATE users SET `+scope.column+` = false WHERE id = $1 AND `+scope.column, userID); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, statusResponse{Status: "unsubscribed"})
		return nil
	}
}
