package webpush

import (
	"slices"
	"strings"
	"testing"
)

func TestCheckEndpointAcceptsKnownServicesOnLabelBoundaries(t *testing.T) {
	for _, endpoint := range []string{
		"https://fcm.googleapis.com/fcm/send/abc",
		"https://updates.push.services.mozilla.com/wpush/v2/abc",
		"https://web.push.apple.com/abc",
		"https://wns2-par02p.notify.windows.com/w/?token=abc",
		"https://fcm.googleapis.com:443/fcm/send/abc",
		"https://eu.fcm.googleapis.com/x",
	} {
		if err := CheckEndpoint(endpoint, nil); err != nil {
			t.Errorf("%s: %v", endpoint, err)
		}
	}
}

func TestCheckEndpointRefusesEverythingElse(t *testing.T) {
	for _, endpoint := range []string{
		"http://fcm.googleapis.com/x",
		"https://evilfcm.googleapis.com/x",
		"https://fcm.googleapis.com.evil.com/x",
		"https://evil.com/fcm.googleapis.com",
		"https://fcm.googleapis.com@evil.com/x",
		"https://user:pw@fcm.googleapis.com/x",
		"https://fcm.googleapis.com:8443/x",
		"https://fcm.googleapis.com/x#frag",
		"https://FCM.googleapis.com/x",
		"https://fcm.googleapis.com./x",
		"https://127.0.0.1/x",
		"https://[::1]/x",
		"https://localhost/x",
		"https://fcm.googleapis.com%2eevil.com/x",
		"https://fcm.googleapis.com\\@evil.com/x",
		"https://" + strings.Repeat("a", MaxEndpointLength) + ".fcm.googleapis.com/x",
		"fcm.googleapis.com/x",
		"",
	} {
		if err := CheckEndpoint(endpoint, nil); err == nil {
			t.Errorf("%q was accepted", endpoint)
		}
	}
}

func TestCheckEndpointAcceptsExtraHostsOnLabelBoundaries(t *testing.T) {
	extra := []string{"push.example.org"}
	if err := CheckEndpoint("https://push.example.org/x", extra); err != nil {
		t.Error(err)
	}
	if err := CheckEndpoint("https://a.push.example.org/x", extra); err != nil {
		t.Error(err)
	}
	if err := CheckEndpoint("https://xpush.example.org/x", extra); err == nil {
		t.Error("a host that only ends in the same letters was accepted")
	}
	if err := CheckEndpoint("https://push.example.org/x", nil); err == nil {
		t.Error("an extra host was accepted without being added")
	}
}

func TestParseExtraHosts(t *testing.T) {
	got, err := ParseExtraHosts(" Push.Example.org, ,example.net,push.example.org ")
	if err != nil || !slices.Equal(got, []string{"push.example.org", "example.net"}) {
		t.Errorf("got %v, %v", got, err)
	}
	if got, err := ParseExtraHosts(""); err != nil || len(got) != 0 {
		t.Errorf("empty list: %v, %v", got, err)
	}
	for _, bad := range []string{"com", "*.example.com", "example.com:443", "https://example.com", "10.0.0.1", "1.2.3", "[::1]", "-a.example.com", "exa mple.com", "exämple.com", "example..com", "example.com/", "co.uk", "github.io", "herokuapp.com", "blogspot.com"} {
		if _, err := ParseExtraHosts(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
