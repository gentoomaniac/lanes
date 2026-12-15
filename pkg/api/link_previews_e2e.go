//go:build e2e

package api

import (
	"os"

	"github.com/gentoomaniac/lanes/pkg/linkpreview"
)

// The browser test (web/e2e/run.sh) builds the server with -tags e2e and serves its test pages
// from 127.0.0.1. This is the only way outside the Go tests to make the fetcher reach a local
// address, and it allows exactly that one "ip:port", so no normal build has it.
func init() {
	if address := os.Getenv("LANES_E2E_PREVIEW_ADDRESS"); address != "" {
		fetcherOptions = append(fetcherOptions, linkpreview.AllowForTests(func(hostPort string) bool { return hostPort == address }))
	}
}
