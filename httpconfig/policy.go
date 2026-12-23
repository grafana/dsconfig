package httpconfig

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// requestPolicy decides whether a request may be sent. It returns nil to allow
// the request and an error to refuse it, and must not change the request.
//
// It sees the whole request, so a rule can look at more than the destination.
type requestPolicy func(*http.Request) error

// onlyDestination refuses every request whose scheme, host or port differs from
// those of endpoint, and every URL that carries credentials, which would take
// the place of the configured ones.
func onlyDestination(endpoint *url.URL) requestPolicy {
	allowed := destinationOf(endpoint)
	return func(req *http.Request) error {
		got := destinationOf(req.URL)
		switch {
		case got != allowed:
			return &DestinationError{Destination: got.String()}
		case req.URL.User != nil:
			return &DestinationError{Destination: got.String(), Reason: "the URL must not contain credentials"}
		}
		return nil
	}
}

// destination is the scheme, host and port a request is sent to.
type destination struct{ scheme, host, port string }

func destinationOf(u *url.URL) destination {
	d := destination{scheme: u.Scheme, host: asciiLower(u.Hostname()), port: u.Port()}
	if d.port == "" {
		switch d.scheme {
		case "http":
			d.port = "80"
		case "https":
			d.port = "443"
		}
	}
	return d
}

// asciiLower folds ASCII only. Unicode case folding can make two different host
// names compare equal.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}, s)
}

func (d destination) String() string {
	return d.scheme + "://" + net.JoinHostPort(d.host, d.port)
}
