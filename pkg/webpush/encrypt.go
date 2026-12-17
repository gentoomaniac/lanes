// Package webpush sends Web Push messages (RFC 8030) on the standard library: the payload is
// encrypted with aes128gcm (RFC 8291) and the request is authorised with a VAPID token (RFC 8292).
package webpush

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	// recordSize is the record size announced in the header. A push service accepts at most 4096
	// bytes of body, and the whole message is one record, so this is also the size limit.
	recordSize = 4096
	// headerSize is salt (16), record size (4), key id length (1) and the sender's public key (65).
	headerSize = 16 + 4 + 1 + 65
	tagSize    = 16
	// MaxPlaintext is the longest message Encrypt takes: what is left of the record after the
	// header, the delimiter byte and the authentication tag.
	MaxPlaintext = recordSize - headerSize - 1 - tagSize

	authSecretSize = 16
	// recordDelimiter ends the data of the last record (RFC 8188 section 2).
	recordDelimiter = 0x02
)

// Encrypt makes the request body for a subscription with a fresh sender key and salt. The
// plaintext is padded so that its length plus the delimiter is a multiple of padTo, which hides
// its exact length from the push service.
func Encrypt(plaintext, p256dh, auth []byte, padTo int) ([]byte, error) {
	senderKey, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return encrypt(plaintext, p256dh, auth, salt, senderKey, padTo)
}

// encrypt is Encrypt with the random inputs given, so that the test can use the fixed ones of
// RFC 8291 appendix A.
func encrypt(plaintext, p256dh, auth, salt []byte, senderKey *ecdh.PrivateKey, padTo int) ([]byte, error) {
	if len(auth) != authSecretSize {
		return nil, fmt.Errorf("the auth secret has %d bytes, want %d", len(auth), authSecretSize)
	}
	receiverKey, err := ecdh.P256().NewPublicKey(p256dh)
	if err != nil {
		return nil, fmt.Errorf("the receiver's public key: %w", err)
	}
	padded := len(plaintext) + 1
	if padTo > 0 {
		padded = (padded + padTo - 1) / padTo * padTo
	}
	if padded-1 > MaxPlaintext {
		return nil, errors.New("the message is too long for one push record")
	}
	shared, err := senderKey.ECDH(receiverKey)
	if err != nil {
		return nil, err
	}

	senderPublic := senderKey.PublicKey().Bytes()
	keyInfo := append([]byte("WebPush: info\x00"), p256dh...)
	keyInfo = append(keyInfo, senderPublic...)
	prkKey, err := hkdf.Extract(sha256.New, shared, auth)
	if err != nil {
		return nil, err
	}
	ikm, err := hkdf.Expand(sha256.New, prkKey, string(keyInfo), 32)
	if err != nil {
		return nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, err
	}
	contentKey, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(contentKey)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	record := make([]byte, padded) // zero padding after the delimiter
	copy(record, plaintext)
	record[len(plaintext)] = recordDelimiter

	body := make([]byte, 0, headerSize+padded+tagSize)
	body = append(body, salt...)
	body = binary.BigEndian.AppendUint32(body, recordSize)
	body = append(body, byte(len(senderPublic)))
	body = append(body, senderPublic...)
	return aead.Seal(body, nonce, record, nil), nil
}
