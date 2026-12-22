package httpconfig

import (
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
)

const guardName = "httpconfig-destination-guard"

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

// restrictTo returns a middleware hook that adds a destination guard after any
// middlewares that existing leaves. The guard runs last, so it sees the URL that
// is about to be sent, on every round trip including redirects.
func restrictTo(endpoint *url.URL, existing httpclient.ConfigureMiddlewareFunc) httpclient.ConfigureMiddlewareFunc {
	allowed := destinationOf(endpoint)
	guard := httpclient.NamedMiddlewareFunc(guardName, func(_ httpclient.Options, next http.RoundTripper) http.RoundTripper {
		return httpclient.RoundTripperFunc(func(req *http.Request) (*http.Response, error) {
			if got := destinationOf(req.URL); got != allowed {
				if req.Body != nil {
					_ = req.Body.Close()
				}
				return nil, &DestinationError{Destination: got.String()}
			}
			return next.RoundTrip(req)
		})
	})
	return func(opts httpclient.Options, middlewares []httpclient.Middleware) []httpclient.Middleware {
		if existing != nil {
			middlewares = existing(opts, middlewares)
		}
		return append(middlewares, guard)
	}
}
