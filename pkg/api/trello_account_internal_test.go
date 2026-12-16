package api

import (
	"bytes"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

func TestStoredCredentialsRoundTripAndAreBoundToTheUser(t *testing.T) {
	t.Parallel()
	s := &Server{db: dbtest.New(t), cfg: config.Config{}}
	secret := trelloCredentials{APIKey: "the-key", Token: "the-secret-token"}

	sealed, err := s.sealCredentials(t.Context(), "user-a", secret)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte(secret.Token)) || bytes.Contains(sealed, []byte(secret.APIKey)) {
		t.Fatal("the sealed credentials contain plaintext")
	}
	opened, err := s.openCredentials(t.Context(), "user-a", sealed)
	if err != nil || opened != secret {
		t.Fatalf("opened %+v: %v", opened, err)
	}
	if _, err := s.openCredentials(t.Context(), "user-b", sealed); err == nil {
		t.Error("credentials of one user opened for another")
	}

	again, err := s.sealCredentials(t.Context(), "user-a", secret)
	if err != nil || bytes.Equal(again, sealed) {
		t.Errorf("sealing twice must use fresh nonces: %v", err)
	}
	if _, err := s.openCredentials(t.Context(), "user-a", again); err != nil {
		t.Errorf("the key must stay the same between calls: %v", err)
	}
}
