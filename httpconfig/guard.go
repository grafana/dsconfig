package httpconfig

import (
	"net/http"

	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
)

const guardName = "httpconfig-destination-guard"

// restrictTo returns a middleware hook that adds a guard enforcing policy after
// any middlewares that existing leaves. The guard runs last, so it sees the
// request that is about to be sent, on every round trip including redirects.
func restrictTo(policy requestPolicy, existing httpclient.ConfigureMiddlewareFunc) httpclient.ConfigureMiddlewareFunc {
	guard := httpclient.NamedMiddlewareFunc(guardName, func(_ httpclient.Options, next http.RoundTripper) http.RoundTripper {
		return httpclient.RoundTripperFunc(func(req *http.Request) (*http.Response, error) {
			if err := policy(req); err != nil {
				if req.Body != nil {
					_ = req.Body.Close()
				}
				return nil, err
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
