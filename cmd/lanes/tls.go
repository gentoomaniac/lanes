package main

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"time"

	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/storage"
	"github.com/gentoomaniac/lanes/pkg/tlscert"
)

// listen opens the TCP listener, with the TLS handshake in front when Lanes serves HTTPS. The
// http.Server needs nothing else: it speaks HTTP/2 on the TLS connections that negotiated h2.
func listen(cfg config.Config, now time.Time) (net.Listener, error) {
	tcp, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return nil, err
	}
	listener := newStallBoundListener(tcp, writeStallTimeout)
	if !cfg.ServesTLS() {
		return listener, nil
	}
	tlsConfig, err := serverTLSConfig(cfg, now)
	if err != nil {
		listener.Close()
		return nil, err
	}
	return tls.NewListener(listener, tlsConfig), nil
}

// serverTLSConfig is what Lanes serves HTTPS with, from the given certificate or a self-signed one.
// h2 comes first so that browsers open one connection instead of six, which also lifts the
// per-tab limit for event streams.
func serverTLSConfig(cfg config.Config, now time.Time) (*tls.Config, error) {
	var cert tls.Certificate
	var err error
	if cfg.TLSSelfSigned {
		hosts := []string{"localhost", "127.0.0.1", "::1"}
		if u, parseErr := url.Parse(cfg.PublicURL); parseErr == nil && u.Hostname() != "" {
			hosts = append(hosts, u.Hostname())
		}
		cert, err = tlscert.Load(filepath.Join(cfg.AttachmentsDir, storage.TLSDir), hosts, now)
	} else {
		cert, err = tls.LoadX509KeyPair(cfg.TLSCert, cfg.TLSKey)
	}
	if err != nil {
		return nil, fmt.Errorf("certificate: %w", err)
	}
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{"h2", "http/1.1"},
		MinVersion:   tls.VersionTLS12,
	}, nil
}
