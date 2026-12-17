package webpush

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestSignMakesAnES256JWTThatVerifies(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	expires := time.Unix(1_800_000_000, 0)

	token, err := Sign(key, "https://push.example.net", "mailto:push@example.com", expires)
	if err != nil {
		t.Fatal(err)
	}

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token %q has %d parts", token, len(parts))
	}
	var header map[string]string
	if err := json.Unmarshal(decode(t, parts[0]), &header); err != nil || header["alg"] != "ES256" || header["typ"] != "JWT" {
		t.Errorf("header = %v, %v", header, err)
	}
	var claims struct {
		Aud string
		Exp int64
		Sub string
	}
	if err := json.Unmarshal(decode(t, parts[1]), &claims); err != nil {
		t.Fatal(err)
	}
	if claims.Aud != "https://push.example.net" || claims.Exp != expires.Unix() || claims.Sub != "mailto:push@example.com" {
		t.Errorf("claims = %+v", claims)
	}
	signature := decode(t, parts[2])
	if len(signature) != 64 {
		t.Fatalf("the signature has %d bytes, want 64 (r||s)", len(signature))
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r, s := new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])
	if !ecdsa.Verify(&key.PublicKey, digest[:], r, s) {
		t.Error("the signature does not verify with the public key")
	}
}

func TestSignerReusesATokenUntilLittleLifetimeIsLeft(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	signer := NewSigner(key, "https://lanes.example.com")
	now := time.Unix(1_800_000_000, 0)
	signer.now = func() time.Time { return now }
	const audience = "https://push.example.net"

	first, _ := signer.Authorization(audience)
	now = now.Add(tokenLifetime - refreshMargin - time.Minute) // still more than the margin left
	if again, _ := signer.Authorization(audience); again != first {
		t.Error("a token with enough lifetime left was replaced")
	}
	now = now.Add(2 * time.Minute) // less than the margin left
	refreshed, _ := signer.Authorization(audience)
	if refreshed == first {
		t.Error("a token about to expire was reused")
	}
	other, _ := signer.Authorization("https://other.example.net")
	if other == refreshed {
		t.Error("a token was shared between audiences")
	}
	if !strings.HasPrefix(first, "vapid t=") || !strings.Contains(first, ", k=") {
		t.Errorf("header = %q", first)
	}
}

func TestSignerKeepsAtMostAsManyAudiencesAsTheCapAllows(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	signer := NewSigner(key, "https://lanes.example.com")
	now := time.Unix(1_800_000_000, 0)
	signer.now = func() time.Time { return now }

	for i := range 3 * maxCachedAudiences {
		now = now.Add(time.Second)
		if _, err := signer.Authorization(fmt.Sprintf("https://push%d.example.net", i)); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(signer.tokens); got > maxCachedAudiences {
		t.Errorf("%d cached audiences, want at most %d", got, maxCachedAudiences)
	}
	// The newest one is kept, and a token that expired is not kept at all.
	if _, ok := signer.tokens[fmt.Sprintf("https://push%d.example.net", 3*maxCachedAudiences-1)]; !ok {
		t.Error("the newest audience was evicted")
	}
	now = now.Add(2 * tokenLifetime)
	if _, err := signer.Authorization("https://late.example.net"); err != nil {
		t.Fatal(err)
	}
	if len(signer.tokens) != 1 {
		t.Errorf("%d cached audiences after all expired, want 1", len(signer.tokens))
	}
}
