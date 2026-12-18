package api

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"errors"
)

const (
	// settingTwoFactorKey holds the key that seals the TOTP secrets. It is not the Trello key: a
	// leak of one does not open the other. It is no entry of settingDefs, see storedKey.
	settingTwoFactorKey = "two_factor_key"

	// sealedSecretVersion is the first byte of a sealed secret, so the format can change.
	sealedSecretVersion byte = 1
	// sealedSecretLabel is authenticated with the user id, so that a ciphertext of another kind
	// that is ever sealed with this key does not open as a TOTP secret.
	sealedSecretLabel = "totp"
)

var errSealedSecretUnreadable = errors.New("stored two-step secret cannot be decrypted")

// twoFactorCipher returns the cipher of the two-step key. The key is read once per process and
// the cipher kept, because it is needed inside login transactions, where reading it through the
// pool would hold one connection while asking for another. Callers that run in a transaction
// get it before the transaction opens, so that the first call is never inside one. A failure
// is not kept: the next call tries again.
func (s *Server) twoFactorCipher(ctx context.Context) (cipher.AEAD, error) {
	if cached := s.twoFactorAEAD.Load(); cached != nil {
		return *cached, nil
	}
	aead, err := s.keyedCipher(ctx, settingTwoFactorKey)
	if err != nil {
		return nil, err
	}
	s.twoFactorAEAD.Store(&aead)
	return aead, nil
}

// sealTwoFactorSecret encrypts a TOTP secret for the row of one user: version, nonce, then the
// AES-GCM ciphertext with the user id and the label as authenticated data, so a ciphertext
// copied to another user's row does not open.
func sealTwoFactorSecret(aead cipher.AEAD, userID string, secret []byte) ([]byte, error) {
	sealed := make([]byte, 1, 1+aead.NonceSize()+len(secret)+aead.Overhead())
	sealed[0] = sealedSecretVersion
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	sealed = append(sealed, nonce...)
	return aead.Seal(sealed, nonce, secret, sealedSecretAdditionalData(userID)), nil
}

// openTwoFactorSecret reverses sealTwoFactorSecret. Every failure is the same error: nothing
// says which part was wrong.
func openTwoFactorSecret(aead cipher.AEAD, userID string, sealed []byte) ([]byte, error) {
	if len(sealed) < 1+aead.NonceSize() || sealed[0] != sealedSecretVersion {
		return nil, errSealedSecretUnreadable
	}
	nonce := sealed[1 : 1+aead.NonceSize()]
	secret, err := aead.Open(nil, nonce, sealed[1+aead.NonceSize():], sealedSecretAdditionalData(userID))
	if err != nil {
		return nil, errSealedSecretUnreadable
	}
	return secret, nil
}

func sealedSecretAdditionalData(userID string) []byte {
	return []byte(sealedSecretLabel + "\x00" + userID)
}
