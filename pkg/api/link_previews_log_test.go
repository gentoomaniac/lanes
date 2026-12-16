package api

import "testing"

func TestHostOfKeepsSecretsOutOfLogs(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		"https://user:pw@files.example.com:8443/a/secret?X-Signature=abc#frag": "files.example.com",
		"http://example.com": "example.com",
		"::not a url":        "",
	} {
		if got := hostOf(raw); got != want {
			t.Errorf("hostOf(%q) = %q, want %q", raw, got, want)
		}
	}
}
