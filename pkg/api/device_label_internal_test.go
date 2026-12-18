package api

import "testing"

func TestDeviceLabelNamesBrowserAndSystemWithoutVersions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, userAgent, want string }{
		{"firefox on linux", "Mozilla/5.0 (X11; Linux x86_64; rv:130.0) Gecko/20100101 Firefox/130.0", "Firefox on Linux"},
		{"chrome on windows", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/120.0 Safari/537.36", "Chrome on Windows"},
		{"edge is not chrome", "Mozilla/5.0 (Windows NT 10.0) AppleWebKit/537.36 Chrome/120.0 Safari/537.36 Edg/120.0", "Edge on Windows"},
		{"safari on iphone", "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Safari/604.1", "Safari on iPhone"},
		{"chrome on android", "Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 Chrome/120.0 Mobile Safari/537.36", "Chrome on Android"},
		{"safari on macos", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Safari/605.1.15", "Safari on macOS"},
		{"unknown browser, known system", "curl-like (Linux)", "Browser on Linux"},
		{"unknown browser, unknown system", "something/1.0", "Unknown browser"},
		{"no agent", "", "Unknown browser"},
	} {
		if got := deviceLabel(tc.userAgent); got != tc.want {
			t.Errorf("%s: deviceLabel = %q, want %q", tc.name, got, tc.want)
		}
	}
}
