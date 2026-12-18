// Package totp implements time-based one-time passwords (RFC 6238 on RFC 4226) the way
// authenticator apps use them: HMAC-SHA1, 6 digits, 30 second steps. It is used for the second
// login step, see docs/design.md, "Two-step verification".
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // authenticator apps ignore every other algorithm
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	// SecretBytes is the size of a secret: 160 bits, the recommendation of RFC 4226.
	SecretBytes = 20
	// StepSeconds is the time one code is the current one.
	StepSeconds = 30
	// Digits is the length of a code.
	Digits = 6

	// skewSteps is how many steps on either side of the current one still count, for clocks
	// that differ and for the time it takes to type a code.
	skewSteps = 1
	digitsMod = 1_000_000 // 10^Digits
)

// secretEncoding is how apps read a secret: base32 without padding.
var secretEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewSecret returns a random secret.
func NewSecret() ([]byte, error) {
	secret := make([]byte, SecretBytes)
	if _, err := rand.Read(secret); err != nil {
		return nil, fmt.Errorf("generate totp secret: %w", err)
	}
	return secret, nil
}

// EncodeSecret returns the secret as base32 in groups of four, for reading it off a screen.
func EncodeSecret(secret []byte) string {
	encoded := secretEncoding.EncodeToString(secret)
	groups := make([]string, 0, len(encoded)/4+1)
	for len(encoded) > 4 {
		groups = append(groups, encoded[:4])
		encoded = encoded[4:]
	}
	return strings.Join(append(groups, encoded), " ")
}

// DecodeSecret reads what EncodeSecret wrote (and the ungrouped, unpadded form apps show).
func DecodeSecret(encoded string) ([]byte, error) {
	compact := strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(encoded))
	secret, err := secretEncoding.DecodeString(compact)
	if err != nil {
		return nil, fmt.Errorf("decode totp secret: %w", err)
	}
	return secret, nil
}

// StepOf is the number of the 30 second step that contains t.
func StepOf(t time.Time) int64 {
	return t.Unix() / StepSeconds
}

// Code is the code of one step (RFC 4226's HOTP with the step as the counter).
func Code(secret []byte, step int64) string {
	mac := hmac.New(sha1.New, secret)
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac.Write(counter[:])
	sum := mac.Sum(nil)

	offset := sum[len(sum)-1] & 0x0f
	truncated := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", Digits, truncated%digitsMod)
}

// Verify checks code against the steps around now and returns the step it belongs to. When
// several candidates match (a one in a million coincidence) the latest wins. The caller
// refuses a step that is not greater than the last one it accepted, so a code cannot be
// used twice.
//
// The work does not depend on the code: all candidates are computed and compared in constant
// time and the step is picked without a branch on the comparison.
func Verify(secret []byte, code string, now time.Time) (step int64, ok bool) {
	current := StepOf(now)
	matched := 0
	for candidate := current - skewSteps; candidate <= current+skewSteps; candidate++ {
		isMatch := subtle.ConstantTimeCompare([]byte(Code(secret, candidate)), []byte(code))
		// Candidates run from old to new, so a later match overwrites an earlier one.
		step = int64(subtle.ConstantTimeSelect(isMatch, int(candidate), int(step)))
		matched |= isMatch
	}
	return step, matched == 1
}

// URI is the otpauth:// address that authenticator apps read from a QR code. issuer and
// account are shown in the app; both are percent-encoded.
func URI(issuer, account string, secret []byte) string {
	return fmt.Sprintf("otpauth://totp/%s:%s?secret=%s&issuer=%s&algorithm=SHA1&digits=%d&period=%d",
		escape(issuer), escape(account), secretEncoding.EncodeToString(secret), escape(issuer),
		Digits, StepSeconds)
}

// escape encodes a space as %20, not +, which apps do not decode in the label.
func escape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}
