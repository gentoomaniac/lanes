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

	// unsubscribeTokenVersion is the first byte of every token, so that the format can change
	// without breaking the links in mails that were already sent.
	unsubscribeTokenVersion = 0x01
	unsubscribePurpose      = "unsubscribe"
	uuidBytes               = 16

	// unsubscribesPerAddressPerHour is generous: mailbox providers send the one-click requests of
	// many people from the same few addresses.
	unsubscribesPerAddressPerHour = 120

	unsubscribePath     = "/api/notification-mail/unsubscribe"
	unsubscribePagePath = "/unsubscribe"
)

var errInvalidUnsubscribeLink = badRequest("this unsubscribe link is not valid")

func (s *Server) registerNotificationMailLinkRoutes() {
	s.routeLinkToken("GET "+unsubscribePath, s.redirectToUnsubscribePage)
	s.routeLinkToken("POST "+unsubscribePath, s.unsubscribe)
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

// unsubscribeSignature signs the user and the address the copies go to, so that a token neither
// works for another user nor survives a change of the confirmed address.
func unsubscribeSignature(key []byte, userID [uuidBytes]byte, address string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte{unsubscribeTokenVersion})
	mac.Write([]byte(unsubscribePurpose))
	mac.Write(userID[:])
	mac.Write([]byte(address))
	return mac.Sum(nil)
}

// newUnsubscribeToken is the token in the mails of the user whose copies go to address.
func newUnsubscribeToken(key []byte, userID, address string) (string, error) {
	var id pgtype.UUID
	if err := id.Scan(userID); err != nil {
		return "", err
	}
	token := append([]byte{unsubscribeTokenVersion}, id.Bytes[:]...)
	token = append(token, unsubscribeSignature(key, id.Bytes, address)...)
	return base64.RawURLEncoding.EncodeToString(token), nil
}

// userOfUnsubscribeToken returns the user a token was made for and whose confirmed address it
// was made for, or false for anything else.
func (s *Server) userOfUnsubscribeToken(ctx context.Context, token string) (string, bool, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != 1+uuidBytes+sha256.Size || decoded[0] != unsubscribeTokenVersion {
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
	return userID, hmac.Equal(decoded[1+uuidBytes:], unsubscribeSignature(key, id.Bytes, *address)), nil
}

// redirectToUnsubscribePage answers the GET of a link in a mail with the app page that has the
// button. The GET changes nothing, so that a scanner following the links of a mail unsubscribes
// nobody.
func (s *Server) redirectToUnsubscribePage(w http.ResponseWriter, r *http.Request) error {
	http.Redirect(w, r, unsubscribePagePath+"?token="+url.QueryEscape(r.URL.Query().Get("token")), http.StatusSeeOther)
	return nil
}

// unsubscribe turns the mail copies of the token's user off. It does nothing else.
func (s *Server) unsubscribe(w http.ResponseWriter, r *http.Request) error {
	userID, isValid, err := s.userOfUnsubscribeToken(r.Context(), r.URL.Query().Get("token"))
	if err != nil {
		return err
	}
	if !isValid {
		return errInvalidUnsubscribeLink
	}
	if _, err := s.db.Exec(r.Context(), `UPDATE users SET mail_notifications = false WHERE id = $1 AND mail_notifications`, userID); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, statusResponse{Status: "unsubscribed"})
	return nil
}
