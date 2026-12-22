package httpconfig

import (
	"context"
	"fmt"
	"maps"
	"net/http"

	"github.com/grafana/dsconfig/dsconfig"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
)

// NewClient returns an HTTP client for the instance. It does no network I/O.
// Requests to anywhere other than the configured endpoint, or with credentials
// in the URL, fail with a *DestinationError.
//
// ctx must carry the plugin request's Grafana config, which holds the secure
// socks proxy settings.
func NewClient(ctx context.Context, schema *dsconfig.Schema, in backend.DataSourceInstanceSettings) (*http.Client, error) {
	opts, err := Options(ctx, schema, in)
	if err != nil {
		return nil, err
	}
	client, err := httpclient.NewProvider().New(opts)
	if err != nil {
		return nil, fmt.Errorf("httpconfig: new client: %w", err)
	}
	return client, nil
}

// Options returns the SDK options NewClient builds from, for callers that add
// their own middleware. Leave Middlewares nil, so that the destination guard
// stays in place. The guard is the last middleware ConfigureMiddleware adds: add
// yours before it, as one added after it can change the URL unchecked.
func Options(ctx context.Context, schema *dsconfig.Schema, in backend.DataSourceInstanceSettings) (httpclient.Options, error) {
	spec, err := Resolve(schema, in)
	if err != nil {
		return httpclient.Options{}, err
	}
	// The SDK options carry proxy settings, TLS certificates, connection
	// tuning and metric labels.
	opts, err := in.HTTPClientOptions(ctx)
	if err != nil {
		return httpclient.Options{}, fmt.Errorf("httpconfig: SDK client options: %w", err)
	}
	if opts.ProxyOptions != nil && opts.ProxyOptions.Enabled && opts.ProxyOptions.ClientCfg == nil {
		return httpclient.Options{}, configErrorf("jsonData.enableSecureSocksProxy", "the secure socks proxy is not available")
	}
	apply(&opts, spec)
	if _, err := httpclient.GetTLSConfig(opts); err != nil {
		return httpclient.Options{}, configErrorf("tls", "a certificate or key cannot be parsed")
	}
	return opts, nil
}

// apply replaces what the SDK derived from fixed key names with what spec says.
func apply(opts *httpclient.Options, spec Spec) {
	opts.SigV4 = nil
	opts.BasicAuth = nil
	opts.Header = http.Header{}
	switch spec.Auth.Method {
	case MethodBasic:
		opts.BasicAuth = &httpclient.BasicAuthOptions{User: spec.Auth.Username, Password: spec.Auth.Password.Reveal()}
	case MethodBearer:
		opts.Header.Set("Authorization", "Bearer "+spec.Auth.Token.Reveal())
	}
	// A custom header overrides the auth method's header.
	custom := http.Header{}
	for _, h := range spec.Headers {
		custom.Add(h.Name, h.Value.Reveal())
	}
	maps.Copy(opts.Header, custom)

	timeouts := httpclient.DefaultTimeoutOptions
	if opts.Timeouts != nil {
		timeouts = *opts.Timeouts
	}
	timeouts.Timeout = httpclient.DefaultTimeoutOptions.Timeout
	if spec.RequestTimeout > 0 {
		timeouts.Timeout = spec.RequestTimeout
	}
	opts.Timeouts = &timeouts
	if opts.ProxyOptions != nil && opts.ProxyOptions.Timeouts != nil {
		opts.ProxyOptions.Timeouts.Timeout = timeouts.Timeout
	}

	tlsOpts := httpclient.TLSOptions{}
	if opts.TLS != nil {
		tlsOpts = *opts.TLS
	}
	tlsOpts.InsecureSkipVerify = spec.TLS.InsecureSkipVerify
	opts.TLS = &tlsOpts

	opts.Middlewares = nil
	opts.ConfigureMiddleware = restrictTo(onlyDestination(spec.BaseURL), opts.ConfigureMiddleware)
}
