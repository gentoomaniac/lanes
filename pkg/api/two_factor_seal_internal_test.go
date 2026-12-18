package api

import (
	"bytes"
	"sync"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

func newSealingServer(t *testing.T) *Server {
	t.Helper()
	return &Server{db: dbtest.New(t), cfg: config.Config{}}
}

func TestTwoFactorSecretRoundTripsAndIsBoundToTheUser(t *testing.T) {
	t.Parallel()
	s := newSealingServer(t)
	aead, err := s.twoFactorCipher(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("12345678901234567890")

	sealed, err := sealTwoFactorSecret(aead, "user-a", secret)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, secret) {
		t.Fatal("the sealed secret contains plaintext")
	}
	if sealed[0] != sealedSecretVersion {
		t.Errorf("sealed secret starts with %d, want the version byte", sealed[0])
	}
	opened, err := openTwoFactorSecret(aead, "user-a", sealed)
	if err != nil || !bytes.Equal(opened, secret) {
		t.Fatalf("opened %q: %v", opened, err)
	}
	if _, err := openTwoFactorSecret(aead, "user-b", sealed); err == nil {
		t.Error("the secret of one user opened for another")
	}

	again, err := sealTwoFactorSecret(aead, "user-a", secret)
	if err != nil || bytes.Equal(again, sealed) {
		t.Errorf("sealing twice must use fresh nonces: %v", err)
	}
}

func TestTwoFactorSecretRefusesDamagedAndForeignData(t *testing.T) {
	t.Parallel()
	s := newSealingServer(t)
	aead, err := s.twoFactorCipher(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := sealTwoFactorSecret(aead, "user-a", []byte("12345678901234567890"))
	if err != nil {
		t.Fatal(err)
	}

	for i := range sealed {
		damaged := bytes.Clone(sealed)
		damaged[i] ^= 0x01
		if _, err := openTwoFactorSecret(aead, "user-a", damaged); err == nil {
			t.Fatalf("a flipped bit in byte %d was accepted", i)
		}
	}
	for _, short := range [][]byte{nil, {sealedSecretVersion}, sealed[:1+aead.NonceSize()]} {
		if _, err := openTwoFactorSecret(aead, "user-a", short); err == nil {
			t.Errorf("%d bytes were accepted", len(short))
		}
	}
}

func TestTwoFactorKeyIsOneKeyForAllServersAndNotTheTrelloKey(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	servers := make([]*Server, 8)
	for i := range servers {
		servers[i] = &Server{db: pool, cfg: config.Config{}}
	}

	// Servers that find no key all try to create it at the same moment.
	keys := make([][]byte, len(servers))
	var wg sync.WaitGroup
	for i, s := range servers {
		wg.Go(func() {
			key, err := s.storedKey(t.Context(), settingTwoFactorKey)
			if err != nil {
				t.Error(err)
			}
			keys[i] = key
		})
	}
	wg.Wait()
	for i, key := range keys {
		if len(key) != storedKeyBytes || !bytes.Equal(key, keys[0]) {
			t.Fatalf("server %d got a different key", i)
		}
	}

	trelloKey, err := servers[0].storedKey(t.Context(), settingTrelloTokenKey)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(trelloKey, keys[0]) {
		t.Error("the Trello key and the two-step key are the same")
	}
}

func TestTwoFactorCipherIsReadOnce(t *testing.T) {
	t.Parallel()
	s := newSealingServer(t)
	first, err := s.twoFactorCipher(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// Once cached, the cipher needs no database: this is what lets login transactions use it.
	s.db.Close()
	second, err := s.twoFactorCipher(t.Context())
	if err != nil || first != second {
		t.Errorf("cipher was not cached: %v", err)
	}
}
