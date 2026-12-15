package trello

import (
	"net"
	"net/http"
	"time"

	"github.com/gentoomaniac/lanes/pkg/safenet"
)

// safeTransport is the transport for Trello's real API. It never uses a proxy: through a proxy
// the dialer would only see the proxy's address, not the destination.
func safeTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ResponseHeaderTimeout = headerTimeout
	transport.DialContext = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: safenet.RefuseSpecialAddress}).DialContext
	return transport
}
