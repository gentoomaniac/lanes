package totp_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/totp"
)

// rfcSecret is the SHA-1 test secret of RFC 6238, appendix B.
var rfcSecret = []byte("12345678901234567890")

func TestCodeMatchesTheRFC6238Vectors(t *testing.T) {
	t.Parallel()
	// The RFC lists 8 digit codes; ours are the last 6 of them.
	vectors := []struct {
		unix int64
		want string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
		{2000000000, "279037"},
		{20000000000, "353130"},
	}
	for _, v := range vectors {
		got := totp.Code(rfcSecret, totp.StepOf(time.Unix(v.unix, 0)))
		if got != v.want {
			t.Errorf("code at %d = %s, want %s", v.unix, got, v.want)
		}
	}
}

func TestVerifyAcceptsOneStepEitherSideAndNoMore(t *testing.T) {
	t.Parallel()
	now := time.Unix(1234567890, 0)
	current := totp.StepOf(now)
	cases := []struct {
		offset int64
		ok     bool
	}{{-2, false}, {-1, true}, {0, true}, {1, true}, {2, false}}
	for _, c := range cases {
		step, ok := totp.Verify(rfcSecret, totp.Code(rfcSecret, current+c.offset), now)
		if ok != c.ok {
			t.Errorf("offset %d: ok = %v, want %v", c.offset, ok, c.ok)
		}
		if ok && step != current+c.offset {
			t.Errorf("offset %d: step = %d, want %d", c.offset, step, current+c.offset)
		}
	}
}

func TestVerifyRefusesMalformedCodes(t *testing.T) {
	t.Parallel()
	now := time.Unix(1234567890, 0)
	for _, code := range []string{"", "12345", "1234567", "abcdef", " 005924", "005924 "} {
		if _, ok := totp.Verify(rfcSecret, code, now); ok {
			t.Errorf("code %q was accepted", code)
		}
	}
}

func TestSecretRoundTrip(t *testing.T) {
	t.Parallel()
	secret, err := totp.NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	if len(secret) != totp.SecretBytes {
		t.Fatalf("secret has %d bytes", len(secret))
	}
	shown := totp.EncodeSecret(secret)
	if strings.Count(shown, " ") != 7 || len(strings.ReplaceAll(shown, " ", "")) != 32 {
		t.Errorf("secret is not 32 characters in groups of four: %q", shown)
	}
	back, err := totp.DecodeSecret(strings.ToLower(shown))
	if err != nil || !bytes.Equal(back, secret) {
		t.Errorf("round trip = %x, %v; want %x", back, err, secret)
	}
	if _, err := totp.DecodeSecret("not base32 !"); err == nil {
		t.Error("garbage decoded")
	}
}

func TestURI(t *testing.T) {
	t.Parallel()
	got := totp.URI("Lanes (lanes.example.org:8443)", "ann+work@example.org", rfcSecret)
	want := "otpauth://totp/Lanes%20%28lanes.example.org%3A8443%29:ann%2Bwork%40example.org" +
		"?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&issuer=Lanes%20%28lanes.example.org%3A8443%29" +
		"&algorithm=SHA1&digits=6&period=30"
	if got != want {
		t.Errorf("uri =\n%s\nwant\n%s", got, want)
	}
}
