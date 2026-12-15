package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/gentoomaniac/trello/pkg/config"
)

const (
	sessionCookie = "lanes_session"
	sessionTTL    = 30 * 24 * time.Hour

	minPasswordLength = 8
	// bcrypt ignores everything after 72 bytes, and newer versions reject longer input.
	maxPasswordBytes = 72

	userSearchLimit = 20
)

type user struct {
	ID          string    `json:"id"`
	Email       string    `json:"email"`
	Name        string    `json:"name"`
	AvatarColor string    `json:"avatar_color"`
	Theme       string    `json:"theme"`
	IsAdmin     bool      `json:"is_admin"`
	CreatedAt   time.Time `json:"created_at"`
}

// registrationLockID is the key of the advisory lock that serializes registrations.
const registrationLockID = 7_368_201

const userColumns = `id, email, name, avatar_color, theme, is_admin, created_at`

func scanUser(row pgx.Row) (*user, error) {
	var u user
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.AvatarColor, &u.Theme, &u.IsAdmin, &u.CreatedAt)
	return &u, err
}

func (s *Server) registerAuthRoutes() {
	s.routeOpen("POST /api/auth/register", s.register)
	s.routeOpen("POST /api/auth/login", s.login)
	s.routeOpen("POST /api/auth/logout", s.logout)
	s.routeAuthed("GET /api/me", s.getMe)
	s.routeAuthed("PATCH /api/me", s.patchMe)
	s.routeAuthed("GET /api/users", s.searchUsers)
}

func (s *Server) register(w http.ResponseWriter, r *http.Request, _ *user) error {
	var body struct {
		Email    string `json:"email"`
		Name     string `json:"name"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	email := normalizeEmail(body.Email)
	name := strings.TrimSpace(body.Name)
	if !strings.Contains(email, "@") {
		return badRequest("email is not valid")
	}
	if name == "" {
		return badRequest("name is required")
	}
	if err := checkPassword(body.Password); err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(body.Password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	// The first account becomes the instance admin and may register even when registration
	// is closed, so a fresh install is never locked out. The advisory lock makes concurrent
	// requests on an empty instance take turns, so only one of them is the first.
	var created *user
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock($1)`, registrationLockID); err != nil {
			return err
		}
		settings, err := s.loadSettings(r.Context(), tx)
		if err != nil {
			return err
		}
		created, err = scanUser(tx.QueryRow(r.Context(),
			`WITH first AS (SELECT NOT EXISTS (SELECT 1 FROM users) AS is_first)
			 INSERT INTO users (email, name, password_hash, is_admin)
			 SELECT $1, $2, $3, is_first FROM first WHERE is_first OR $4
			 RETURNING `+userColumns,
			email, name, string(hash), settings.RegistrationMode == config.RegistrationOpen))
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return newError(http.StatusForbidden, "registration is closed")
	}
	if err != nil {
		return err
	}
	if err := s.startSession(w, r, created.ID); err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, created)
	return nil
}

func (s *Server) login(w http.ResponseWriter, r *http.Request, _ *user) error {
	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	var passwordHash string
	row := s.db.QueryRow(r.Context(), `SELECT password_hash, `+userColumns+` FROM users WHERE lower(email) = $1`,
		normalizeEmail(body.Email))
	var u user
	err := row.Scan(&passwordHash, &u.ID, &u.Email, &u.Name, &u.AvatarColor, &u.Theme, &u.IsAdmin, &u.CreatedAt)
	invalid := newError(http.StatusUnauthorized, "wrong email or password")
	if errors.Is(err, pgx.ErrNoRows) {
		return invalid
	}
	if err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(body.Password)) != nil {
		return invalid
	}
	if err := s.startSession(w, r, u.ID); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, u)
	return nil
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, _ *user) error {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		if _, err := s.db.Exec(r.Context(), `DELETE FROM sessions WHERE token_hash = $1`, hashToken(cookie.Value)); err != nil {
			return err
		}
	}
	s.setSessionCookie(w, "", time.Unix(0, 0))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) getMe(w http.ResponseWriter, _ *http.Request, me *user) error {
	writeJSON(w, http.StatusOK, me)
	return nil
}

func (s *Server) patchMe(w http.ResponseWriter, r *http.Request, me *user) error {
	var body struct {
		Name            *string `json:"name"`
		Theme           *string `json:"theme"`
		AvatarColor     *string `json:"avatar_color"`
		Password        *string `json:"password"`
		CurrentPassword string  `json:"current_password"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.Name != nil && strings.TrimSpace(*body.Name) == "" {
		return badRequest("name must not be empty")
	}
	if body.Theme != nil && *body.Theme != "system" && *body.Theme != "light" && *body.Theme != "dark" {
		return badRequest("theme must be system, light or dark")
	}

	var newHash *string
	if body.Password != nil {
		if err := checkPassword(*body.Password); err != nil {
			return err
		}
		var currentHash string
		err := s.db.QueryRow(r.Context(), `SELECT password_hash FROM users WHERE id = $1`, me.ID).Scan(&currentHash)
		if err != nil {
			return err
		}
		if bcrypt.CompareHashAndPassword([]byte(currentHash), []byte(body.CurrentPassword)) != nil {
			return newError(http.StatusForbidden, "current password is wrong")
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(*body.Password), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		hashString := string(hash)
		newHash = &hashString
	}

	var updated *user
	err := s.inTx(r.Context(), func(tx pgx.Tx) error {
		var err error
		updated, err = scanUser(tx.QueryRow(r.Context(),
			`UPDATE users SET name = coalesce($2, name), theme = coalesce($3, theme),
			        avatar_color = coalesce($4, avatar_color), password_hash = coalesce($5, password_hash)
			 WHERE id = $1 RETURNING `+userColumns,
			me.ID, body.Name, body.Theme, body.AvatarColor, newHash))
		if err != nil || newHash == nil {
			return err
		}
		// A changed password logs out every other device; the current session stays.
		cookie, err := r.Cookie(sessionCookie)
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `DELETE FROM sessions WHERE user_id = $1 AND token_hash <> $2`,
			me.ID, hashToken(cookie.Value))
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

func (s *Server) searchUsers(w http.ResponseWriter, r *http.Request, _ *user) error {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	found := []user{}
	if query != "" {
		rows, err := s.db.Query(r.Context(),
			`SELECT `+userColumns+` FROM users
			 WHERE name ILIKE '%' || $1 || '%' OR email ILIKE '%' || $1 || '%'
			 ORDER BY lower(name) LIMIT $2`, escapeLike(query), userSearchLimit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			u, err := scanUser(rows)
			if err != nil {
				return err
			}
			found = append(found, *u)
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	writeJSON(w, http.StatusOK, found)
	return nil
}

// currentUser returns the user of the session cookie, or nil for a logged-out visitor.
func (s *Server) currentUser(r *http.Request) (*user, error) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil, nil
	}
	u, err := scanUser(s.db.QueryRow(r.Context(),
		`SELECT `+userColumns+` FROM users
		 WHERE id = (SELECT user_id FROM sessions WHERE token_hash = $1 AND expires_at > now())`,
		hashToken(cookie.Value)))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID string) error {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	expires := time.Now().Add(sessionTTL)

	if _, err := s.db.Exec(r.Context(), `DELETE FROM sessions WHERE expires_at < now()`); err != nil {
		return err
	}
	_, err := s.db.Exec(r.Context(),
		`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, $3)`,
		hashToken(token), userID, expires)
	if err != nil {
		return err
	}
	s.setSessionCookie(w, token, expires)
	return nil
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
}

// hashToken is what the database stores: a leaked database must not reveal usable sessions.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func checkPassword(password string) error {
	if len(password) < minPasswordLength {
		return badRequest("password must be at least 8 characters")
	}
	if len(password) > maxPasswordBytes {
		return badRequest("password must be at most 72 bytes")
	}
	return nil
}

// escapeLike makes user input match literally inside an ILIKE pattern.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
