// Package tlscert makes the self-signed certificate Lanes serves HTTPS with when no real
// certificate is given.
package tlscert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const (
	certFile = "self-signed.crt"
	keyFile  = "self-signed.key"

	validFor = 365 * 24 * time.Hour
	// renewBefore is how long before the end of its validity a certificate is replaced, so that a
	// server restarted now and then never serves one that is about to expire.
	renewBefore = 30 * 24 * time.Hour
)

// Load returns the self-signed certificate stored in dir if it is still valid for at least
// renewBefore and names exactly hosts (DNS names or IP addresses). Otherwise it makes a new one
// and stores it in dir, so that the browser's exception for it survives restarts.
func Load(dir string, hosts []string, now time.Time) (tls.Certificate, error) {
	hosts = uniqueSorted(hosts)
	if cert, err := tls.LoadX509KeyPair(filepath.Join(dir, certFile), filepath.Join(dir, keyFile)); err == nil {
		if leaf, err := x509.ParseCertificate(cert.Certificate[0]); err == nil && fits(leaf, hosts, now) {
			// A key stored with a looser mode, by an older version or by hand, is tightened.
			return cert, os.Chmod(filepath.Join(dir, keyFile), 0o600)
		}
	}
	return create(dir, hosts, now)
}

// fits reports whether the certificate can stay in use.
func fits(leaf *x509.Certificate, hosts []string, now time.Time) bool {
	if now.Before(leaf.NotBefore) || now.Add(renewBefore).After(leaf.NotAfter) {
		return false
	}
	named := slices.Clone(leaf.DNSNames)
	for _, ip := range leaf.IPAddresses {
		named = append(named, ip.String())
	}
	return slices.Equal(uniqueSorted(named), hosts)
}

func create(dir string, hosts []string, now time.Time) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return tls.Certificate{}, err
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Lanes self-signed"},
		// Backdated a little so that a client with a slightly slow clock accepts it.
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(validFor),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	for _, host := range hosts {
		if ip := net.ParseIP(host); ip != nil {
			template.IPAddresses = append(template.IPAddresses, ip)
		} else {
			template.DNSNames = append(template.DNSNames, host)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return tls.Certificate{}, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return tls.Certificate{}, err
	}
	// The key goes first: a crash in between leaves a new key with the old certificate, which
	// does not match, and the next start makes a fresh pair.
	if err := errors.Join(
		replaceFile(filepath.Join(dir, keyFile), keyPEM, 0o600),
		replaceFile(filepath.Join(dir, certFile), certPEM, 0o644),
	); err != nil {
		return tls.Certificate{}, fmt.Errorf("store the self-signed certificate: %w", err)
	}
	return tls.X509KeyPair(certPEM, keyPEM)
}

// replaceFile writes data to a temporary file next to path and renames it over path, so a reader
// never sees half a file, and sets the mode explicitly: it also fixes the mode of an old file.
func replaceFile(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op after the rename
	_, writeErr := tmp.Write(data)
	if err := errors.Join(writeErr, tmp.Chmod(mode), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func uniqueSorted(hosts []string) []string {
	hosts = slices.Clone(hosts)
	slices.Sort(hosts)
	return slices.Compact(hosts)
}
