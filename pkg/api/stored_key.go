package api

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
)

// storedKeyBytes is the size of a key in server_settings: AES-256.
const storedKeyBytes = 32

// storedKey returns the random key kept in server_settings under settingKey, creating it on
// first use. Two servers racing to create it end up with the same key: the first insert wins
// and both read it back. The key is no setting of the settings page (it is not in settingDefs)
// and no route returns it.
func (s *Server) storedKey(ctx context.Context, settingKey string) ([]byte, error) {
	encoded, err := getSetting(ctx, s.db, settingKey, "")
	if err != nil {
		return nil, err
	}
	if encoded == "" {
		fresh := make([]byte, storedKeyBytes)
		if _, err := rand.Read(fresh); err != nil {
			return nil, err
		}
		raw, err := json.Marshal(base64.StdEncoding.EncodeToString(fresh))
		if err != nil {
			return nil, err
		}
		if _, err := s.db.Exec(ctx, `INSERT INTO server_settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO NOTHING`,
			settingKey, raw); err != nil {
			return nil, err
		}
		if encoded, err = getSetting(ctx, s.db, settingKey, ""); err != nil {
			return nil, err
		}
	}
	return base64.StdEncoding.DecodeString(encoded)
}

// keyedCipher returns the AES-GCM cipher of the key stored under settingKey. It reads the key
// through the pool on every call: inside a transaction that would hold one connection while
// asking for another, so code that runs in one gets its cipher before the transaction opens.
func (s *Server) keyedCipher(ctx context.Context, settingKey string) (cipher.AEAD, error) {
	key, err := s.storedKey(ctx, settingKey)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
