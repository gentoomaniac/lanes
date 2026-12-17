package webpush

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"sync"
	"time"
)

const (
	// tokenLifetime is how long a VAPID token is valid; RFC 8292 allows at most 24 hours.
	tokenLifetime = 12 * time.Hour
	// refreshMargin is how little validity a cached token may have left to be reused, so that a
	// send never carries one that expires in transit.
	refreshMargin = time.Hour
	// maxCachedAudiences bounds the token cache: the push services of a deployment are few, but
	// an extra host covers all its subdomains, which the cache must not grow with.
	maxCachedAudiences = 256
)

var base64URL = base64.RawURLEncoding

// Sign makes the ES256 JWT of RFC 8292: audience is the origin of the push service, subject a
// mailto: or https: address the service can contact.
func Sign(key *ecdsa.PrivateKey, audience, subject string, expires time.Time) (string, error) {
	header, err := json.Marshal(map[string]string{"typ": "JWT", "alg": "ES256"})
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{"aud": audience, "exp": expires.Unix(), "sub": subject})
	if err != nil {
		return "", err
	}
	signingInput := base64URL.EncodeToString(header) + "." + base64URL.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signingInput))
	der, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
	if err != nil {
		return "", err
	}
	var signature struct{ R, S *big.Int }
	if _, err := asn1.Unmarshal(der, &signature); err != nil {
		return "", err
	}
	raw := make([]byte, 64) // JWS wants r and s as fixed-width integers, not DER
	signature.R.FillBytes(raw[:32])
	signature.S.FillBytes(raw[32:])
	return signingInput + "." + base64URL.EncodeToString(raw), nil
}

// PublicKeyBytes is the uncompressed public key that browsers get as applicationServerKey.
func PublicKeyBytes(key *ecdsa.PrivateKey) ([]byte, error) {
	public, err := key.PublicKey.ECDH()
	if err != nil {
		return nil, err
	}
	return public.Bytes(), nil
}

// Signer makes the Authorization header values of one application server, caching a token per
// push service until little of its lifetime is left.
type Signer struct {
	key     *ecdsa.PrivateKey
	subject string
	now     func() time.Time

	mu     sync.Mutex
	tokens map[string]cachedToken // by audience
}

type cachedToken struct {
	value   string
	expires time.Time
}

func NewSigner(key *ecdsa.PrivateKey, subject string) *Signer {
	return &Signer{key: key, subject: subject, now: time.Now, tokens: map[string]cachedToken{}}
}

// makeRoom drops the tokens that are due for a refresh anyway and, if the cache is still full,
// the one that expires first.
func (s *Signer) makeRoom(now time.Time) {
	for audience, token := range s.tokens {
		if token.expires.Sub(now) < refreshMargin {
			delete(s.tokens, audience)
		}
	}
	for len(s.tokens) >= maxCachedAudiences {
		var oldest string
		for audience, token := range s.tokens {
			if oldest == "" || token.expires.Before(s.tokens[oldest].expires) {
				oldest = audience
			}
		}
		delete(s.tokens, oldest)
	}
}

// Authorization is the value of the Authorization header for a push service origin.
func (s *Signer) Authorization(audience string) (string, error) {
	public, err := PublicKeyBytes(s.key)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	token, ok := s.tokens[audience]
	if !ok || token.expires.Sub(now) < refreshMargin {
		expires := now.Add(tokenLifetime)
		value, err := Sign(s.key, audience, s.subject, expires)
		if err != nil {
			return "", err
		}
		s.makeRoom(now)
		token = cachedToken{value: value, expires: expires}
		s.tokens[audience] = token
	}
	return fmt.Sprintf("vapid t=%s, k=%s", token.value, base64URL.EncodeToString(public)), nil
}
