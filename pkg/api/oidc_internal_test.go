package api

import "testing"

func TestSafeNextPath(t *testing.T) {
	t.Parallel()
	for next, want := range map[string]string{
		"":                         "/",
		"/":                        "/",
		"/b/1?x=y#top":             "/b/1?x=y#top",
		"b/1":                      "/",
		"//evil.example":           "/",
		"///evil.example":          "/",
		`/\evil.example`:           "/",
		"https://evil.example/":    "/",
		"javascript:alert(1)":      "/",
		"/ok\nLocation: elsewhere": "/",
		"/%2f%2fevil.example":      "/%2f%2fevil.example",
	} {
		if got := safeNextPath(next); got != want {
			t.Errorf("safeNextPath(%q) = %q, want %q", next, got, want)
		}
	}
}
