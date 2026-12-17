package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/webpush"
)

// The VAPID key pair (RFC 8292) is kept in server_settings like the Trello token key: not in
// settingDefs, not a field of the settings API, and no route returns the private key. Browsers
// bind a push subscription to the public key, so replacing the pair ends every subscription.
const (
	settingVAPIDPrivateKey = "vapid_private_key"
	settingVAPIDPublicKey  = "vapid_public_key"

	// vapidKeyIDLength is how many characters of the public key's hash tell browsers which key
	// their subscription was made with.
	vapidKeyIDLength = 8
)

const auditPushKeysRotated = "push.keys_rotated"

type vapidKeys struct {
	private *ecdsa.PrivateKey
	// publicKey is what pushManager.subscribe takes as applicationServerKey: the uncompressed
	// point, base64url without padding.
	publicKey string
	keyID     string
}

// vapidKeyID is the first characters of the hex SHA-256 of the public key.
func vapidKeyID(public []byte) string {
	sum := sha256.Sum256(public)
	return hex.EncodeToString(sum[:])[:vapidKeyIDLength]
}

// lockVAPIDKeys serialises the creation and the rotation of the pair, which are made of two rows.
func lockVAPIDKeys(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('vapid_keys', 0))`)
	return err
}

// readVAPIDKeys returns the stored pair, or nil when there is none yet.
func readVAPIDKeys(ctx context.Context, q querier) (*vapidKeys, error) {
	encodedPrivate, err := getSetting(ctx, q, settingVAPIDPrivateKey, "")
	if err != nil || encodedPrivate == "" {
		return nil, err
	}
	encodedPublic, err := getSetting(ctx, q, settingVAPIDPublicKey, "")
	if err != nil {
		return nil, err
	}
	raw, err := base64.RawURLEncoding.DecodeString(encodedPrivate)
	if err != nil {
		return nil, err
	}
	private, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return nil, err
	}
	public, err := webpush.PublicKeyBytes(private)
	if err != nil {
		return nil, err
	}
	if base64.RawURLEncoding.EncodeToString(public) != encodedPublic {
		return nil, errors.New("the stored VAPID public key does not belong to the private key")
	}
	return &vapidKeys{private: private, publicKey: encodedPublic, keyID: vapidKeyID(public)}, nil
}

// writeVAPIDKeys makes a new pair and stores it. A row that exists stays (ON CONFLICT DO NOTHING),
// so the caller reads the pair back to see which one won.
func writeVAPIDKeys(ctx context.Context, tx pgx.Tx) error {
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	scalar, err := private.Bytes()
	if err != nil {
		return err
	}
	public, err := webpush.PublicKeyBytes(private)
	if err != nil {
		return err
	}
	for key, value := range map[string][]byte{settingVAPIDPrivateKey: scalar, settingVAPIDPublicKey: public} {
		encoded, err := json.Marshal(base64.RawURLEncoding.EncodeToString(value))
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO server_settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO NOTHING`, key, encoded); err != nil {
			return err
		}
	}
	return nil
}

// vapidKeys returns the key pair, creating it on first use.
func (s *Server) vapidKeys(ctx context.Context) (*vapidKeys, error) {
	if keys, err := readVAPIDKeys(ctx, s.db); keys != nil || err != nil {
		return keys, err
	}
	var keys *vapidKeys
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := lockVAPIDKeys(ctx, tx); err != nil {
			return err
		}
		var err error
		if keys, err = readVAPIDKeys(ctx, tx); keys != nil || err != nil {
			return err
		}
		if err := writeVAPIDKeys(ctx, tx); err != nil {
			return err
		}
		keys, err = readVAPIDKeys(ctx, tx)
		return err
	})
	return keys, err
}

type resetPushKeysResponse struct {
	VAPIDKeyID string `json:"vapid_key_id"`
}

// resetPushKeys replaces the VAPID key pair (instance admins, password confirmed). Every
// subscription is bound to the old public key, so they all go, in the same transaction.
func (s *Server) resetPushKeys(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	var newKeys *vapidKeys
	err := s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := s.requireActiveAdminTx(r, tx, me); err != nil {
			return err
		}
		if err := requireSudoTx(r, tx, me); err != nil {
			return err
		}
		if err := lockVAPIDKeys(r.Context(), tx); err != nil {
			return err
		}
		oldKeys, err := readVAPIDKeys(r.Context(), tx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM server_settings WHERE key = ANY($1)`,
			[]string{settingVAPIDPrivateKey, settingVAPIDPublicKey}); err != nil {
			return err
		}
		if err := writeVAPIDKeys(r.Context(), tx); err != nil {
			return err
		}
		if newKeys, err = readVAPIDKeys(r.Context(), tx); err != nil {
			return err
		}
		// Every subscription is bound to the old key; the tombstones go with them, as no endpoint
		// of the old key can come back.
		deleted, err := tx.Exec(r.Context(), `DELETE FROM push_subscriptions`)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM push_endpoint_tombstones`); err != nil {
			return err
		}
		details := map[string]any{"new_key_id": newKeys.keyID, "subscriptions_deleted": deleted.RowsAffected()}
		if oldKeys != nil {
			details["old_key_id"] = oldKeys.keyID
		}
		return recordAudit(r.Context(), tx, auditEntry{
			Kind: auditPushKeysRotated, TargetType: auditTargetSetting, TargetID: settingPushEnabled, Details: details,
		})
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, resetPushKeysResponse{VAPIDKeyID: newKeys.keyID})
	return nil
}
