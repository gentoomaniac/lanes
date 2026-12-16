package tlscert

import (
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

func leafOf(t *testing.T, dir string, hosts []string, at time.Time) *x509.Certificate {
	t.Helper()
	cert, err := Load(dir, hosts, at)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return leaf
}

func TestLoadMakesCertificateForHosts(t *testing.T) {
	t.Parallel()
	leaf := leafOf(t, t.TempDir(), []string{"lanes.example.com", "127.0.0.1", "localhost"}, now)
	for _, host := range []string{"lanes.example.com", "localhost", "127.0.0.1"} {
		if err := leaf.VerifyHostname(host); err != nil {
			t.Errorf("%s: %v", host, err)
		}
	}
	if err := leaf.VerifyHostname("other.example.com"); err == nil {
		t.Error("certificate also fits an unlisted host")
	}
}

func TestLoadReusesStoredCertificate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	first := leafOf(t, dir, []string{"localhost", "lanes.example.com"}, now)
	// Same hosts in another order, a month later: still the same certificate.
	second := leafOf(t, dir, []string{"lanes.example.com", "localhost"}, now.Add(30*24*time.Hour))
	if first.SerialNumber.Cmp(second.SerialNumber) != 0 {
		t.Fatal("a valid certificate was replaced")
	}
}

func TestLoadReplacesCertificateWhenHostsChange(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	first := leafOf(t, dir, []string{"localhost"}, now)
	second := leafOf(t, dir, []string{"localhost", "lanes.example.com"}, now)
	if first.SerialNumber.Cmp(second.SerialNumber) == 0 {
		t.Fatal("the certificate was kept although the hosts changed")
	}
	if err := second.VerifyHostname("lanes.example.com"); err != nil {
		t.Fatal(err)
	}
}

func TestLoadReplacesExpiringCertificate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	hosts := []string{"localhost"}
	first := leafOf(t, dir, hosts, now)
	later := now.Add(validFor - renewBefore + time.Hour)
	second := leafOf(t, dir, hosts, later)
	if first.SerialNumber.Cmp(second.SerialNumber) == 0 {
		t.Fatal("a certificate about to expire was kept")
	}
	if !later.Before(second.NotAfter) {
		t.Fatal("the new certificate is already expired")
	}
}

func TestLoadReplacesBrokenFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	first := leafOf(t, dir, []string{"localhost"}, now)
	if err := os.WriteFile(filepath.Join(dir, certFile), []byte("not a certificate"), 0o644); err != nil {
		t.Fatal(err)
	}
	second := leafOf(t, dir, []string{"localhost"}, now)
	if first.SerialNumber.Cmp(second.SerialNumber) == 0 {
		t.Fatal("broken files were not replaced")
	}
}

func TestLoadTightensTheKeyMode(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	leafOf(t, dir, []string{"localhost"}, now)
	keyPath := filepath.Join(dir, keyFile)
	if err := os.Chmod(keyPath, 0o644); err != nil {
		t.Fatal(err)
	}
	leafOf(t, dir, []string{"localhost"}, now)
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("key mode %v, want 0600", info.Mode().Perm())
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".tmp-*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}
