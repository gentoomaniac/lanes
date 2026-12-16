//go:build !e2e

package api

import "testing"

// A normal build has no way to make the fetcher reach loopback or private addresses: the options
// are empty, and the only code that fills them is behind the e2e build tag.
func TestNormalBuildsAddNoFetcherExemptions(t *testing.T) {
	t.Parallel()
	if len(fetcherOptions) != 0 {
		t.Fatalf("%d fetcher options in a normal build", len(fetcherOptions))
	}
}
