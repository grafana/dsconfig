package httpconfig

import (
	"context"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/grafana/dsconfig/dsconfig"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
	"github.com/grafana/grafana-plugin-sdk-go/backend/proxy"
	"github.com/grafana/grafana-plugin-sdk-go/config"
)

// recorder is a server that keeps the requests it receives.
type recorder struct {
	*httptest.Server
	requests []*http.Request
}

func newRecorder(t *testing.T, handler http.HandlerFunc) *recorder {
	t.Helper()
	r := &recorder{}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.requests = append(r.requests, req)
		if handler != nil {
			handler(w, req)
		}
	}))
	t.Cleanup(r.Close)
	return r
}

func newClient(t *testing.T, schema *dsconfig.Schema, in backend.DataSourceInstanceSettings) *http.Client {
	t.Helper()
	client, err := NewClient(context.Background(), schema, in)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func get(client *http.Client, url string) error {
	res, err := client.Get(url)
	if err != nil {
		return err
	}
	return res.Body.Close()
}

func TestClientSendsConfiguredAuthAndHeaders(t *testing.T) {
	selector := parseSchema(t, selectorSchemaJSON)
	headerSetting := `{"httpHeaderName1": "x-api-key"}`
	authorization := `{"httpHeaderName1": "authorization"}`
	token := map[string]string{"authToken": "fake-token"}
	tests := []struct {
		name   string
		schema *dsconfig.Schema
		in     func(url string) backend.DataSourceInstanceSettings
		want   map[string]string // header values; "" means absent
	}{
		{
			name: "no auth", schema: selector,
			in:   func(u string) backend.DataSourceInstanceSettings { return instance(u, `{}`, basicSecret) },
			want: map[string]string{"Authorization": ""},
		},
		{
			name: "basic auth and a custom header", schema: selector,
			in: func(u string) backend.DataSourceInstanceSettings {
				return instance(u, headerSetting, map[string]string{"basicAuthPassword": "fake-password", "httpHeaderValue1": "fake-key"}, basicAuth)
			},
			want: map[string]string{"Authorization": "Basic ZmFrZS11c2VyOmZha2UtcGFzc3dvcmQ=", "X-Api-Key": "fake-key"},
		},
		{
			name: "custom header overrides basic auth", schema: selector,
			in: func(u string) backend.DataSourceInstanceSettings {
				return instance(u, authorization, map[string]string{"basicAuthPassword": "fake-password", "httpHeaderValue1": "fake-custom"}, basicAuth)
			},
			want: map[string]string{"Authorization": "fake-custom"},
		},
		{
			name: "bearer token", schema: schemaOf(t, tokenFields),
			in:   func(u string) backend.DataSourceInstanceSettings { return instance(u, `{}`, token) },
			want: map[string]string{"Authorization": "Bearer fake-token"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newRecorder(t, nil)
			if err := get(newClient(t, tt.schema, tt.in(server.URL)), server.URL); err != nil {
				t.Fatal(err)
			}
			for name, want := range tt.want {
				if got := strings.Join(server.requests[0].Header.Values(name), ","); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
		})
	}
}

// A plugin that still adds its own Authorization header on top of the client
// sends one header, not two.
func TestClientSendsOneBearerHeader(t *testing.T) {
	server := newRecorder(t, nil)
	client := newClient(t, schemaOf(t, tokenFields), instance(server.URL, `{}`, map[string]string{"authToken": "fake-token"}))
	req, err := http.NewRequest(http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Add("Authorization", "Bearer fake-own-token")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if got := server.requests[0].Header.Values("Authorization"); len(got) != 1 || got[0] != "Bearer fake-token" {
		t.Errorf("Authorization = %q", got)
	}
}

func TestClientTimeoutIsNeverZero(t *testing.T) {
	schema := parseSchema(t, selectorSchemaJSON)
	for jsonData, want := range map[string]time.Duration{
		`{}`:             30 * time.Second,
		`{"timeout": 0}`: 30 * time.Second,
		`{"timeout": 5}`: 5 * time.Second,
	} {
		if got := newClient(t, schema, instance("http://example.test", jsonData, nil)).Timeout; got != want {
			t.Errorf("%s: Timeout = %v, want %v", jsonData, got, want)
		}
	}
}

// A redirect away from the endpoint is refused before anything is sent, so the
// other server sees no credentials or secret headers.
func TestClientRefusesOtherDestinations(t *testing.T) {
	other := newRecorder(t, nil)
	otherHost := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)
	in := func(u string) backend.DataSourceInstanceSettings {
		return instance(u, `{"httpHeaderName1": "X-Api-Key"}`,
			map[string]string{"basicAuthPassword": "fake-password", "httpHeaderValue1": "fake-key"}, basicAuth)
	}
	tests := []struct {
		name, method, target string
		status               int
	}{
		{"redirect to another port", http.MethodGet, other.URL, http.StatusFound},
		{"redirect to another host", http.MethodGet, otherHost, http.StatusFound},
		{"redirect that replays the body", http.MethodPost, otherHost, http.StatusTemporaryRedirect},
		{"redirect to another scheme", http.MethodGet, "https://127.0.0.1:1", http.StatusFound},
	}
	schema := parseSchema(t, selectorSchemaJSON)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newRecorder(t, func(w http.ResponseWriter, req *http.Request) {
				http.Redirect(w, req, tt.target, tt.status)
			})
			req, err := http.NewRequest(tt.method, server.URL, strings.NewReader("fake-body"))
			if err != nil {
				t.Fatal(err)
			}
			res, err := newClient(t, schema, in(server.URL)).Do(req)
			if err == nil {
				_ = res.Body.Close()
			}
			var refused *DestinationError
			if !errors.As(err, &refused) {
				t.Fatalf("error = %v, want *DestinationError", err)
			}
		})
	}
	t.Run("request made directly", func(t *testing.T) {
		client := newClient(t, schema, in("http://example.test"))
		var refused *DestinationError
		if err := get(client, otherHost); !errors.As(err, &refused) {
			t.Fatalf("error = %v, want *DestinationError", err)
		}
	})
	if len(other.requests) != 0 {
		t.Errorf("the other server received %d requests", len(other.requests))
	}
}

func TestClientFollowsSameDestinationRedirect(t *testing.T) {
	server := newRecorder(t, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/old" {
			http.Redirect(w, req, "/new", http.StatusFound)
		}
	})
	in := instance(server.URL, `{}`, basicSecret, basicAuth)
	if err := get(newClient(t, parseSchema(t, selectorSchemaJSON), in), server.URL+"/old"); err != nil {
		t.Fatal(err)
	}
	if len(server.requests) != 2 || server.requests[1].Header.Get("Authorization") == "" {
		t.Errorf("requests = %d, want 2 with credentials", len(server.requests))
	}
}

func TestDestinationGuardStaysInPlace(t *testing.T) {
	server, other := newRecorder(t, nil), newRecorder(t, nil)
	opts, err := Options(context.Background(), parseSchema(t, selectorSchemaJSON), instance(server.URL, `{}`, basicSecret, basicAuth))
	if err != nil {
		t.Fatal(err)
	}
	otherURL, err := url.Parse(other.URL)
	if err != nil {
		t.Fatal(err)
	}
	rewrite := httpclient.MiddlewareFunc(func(_ httpclient.Options, next http.RoundTripper) http.RoundTripper {
		return httpclient.RoundTripperFunc(func(req *http.Request) (*http.Response, error) {
			req = req.Clone(req.Context())
			req.URL.Host = otherURL.Host
			return next.RoundTrip(req)
		})
	})
	tests := map[string]func() (*http.Client, error){
		"caller replaces Middlewares and calls httpclient.New": func() (*http.Client, error) {
			changed := opts
			changed.Middlewares = []httpclient.Middleware{httpclient.BasicAuthenticationMiddleware()}
			return httpclient.New(changed)
		},
		"middleware rewrites the URL": func() (*http.Client, error) {
			changed := opts
			changed.Middlewares = []httpclient.Middleware{rewrite}
			return httpclient.NewProvider().New(changed)
		},
	}
	for name, build := range tests {
		t.Run(name, func(t *testing.T) {
			client, err := build()
			if err != nil {
				t.Fatal(err)
			}
			var refused *DestinationError
			if err := get(client, other.URL); !errors.As(err, &refused) {
				t.Fatalf("error = %v, want *DestinationError", err)
			}
		})
	}
	if len(other.requests) != 0 {
		t.Errorf("the other server received %d requests", len(other.requests))
	}
}

func TestRestrictToKeepsExistingMiddlewareHook(t *testing.T) {
	existing := func(_ httpclient.Options, m []httpclient.Middleware) []httpclient.Middleware {
		return append(m, httpclient.CustomHeadersMiddleware())
	}
	policy := onlyDestination(&url.URL{Scheme: "http", Host: "example.test"})
	got := restrictTo(policy, existing)(httpclient.Options{}, nil)
	if len(got) != 2 || got[1].(httpclient.MiddlewareName).MiddlewareName() != guardName {
		t.Errorf("middlewares = %v, want the existing one then the guard", got)
	}
}

func TestDestinationOf(t *testing.T) {
	tests := []struct {
		a, b string
		same bool
	}{
		{"http://example.test", "http://EXAMPLE.test:80/path?q=1", true},
		{"https://example.test", "https://example.test:443", true},
		{"http://[::1]", "http://[::1]:80", true},
		{"http://example.test", "https://example.test", false},
		{"https://example.test", "https://example.test:8443", false},
		{"http://example.test", "http://example.test.", false},
		{"http://example.test", "http://sub.example.test", false},
		{"http://example.test", "http://ex\u0130mple.test", false},
		{"http://exim.test", "http://ex\u0130m.test", false},
	}
	for _, tt := range tests {
		a, errA := url.Parse(tt.a)
		b, errB := url.Parse(tt.b)
		if errA != nil || errB != nil {
			t.Fatal(errA, errB)
		}
		if got := destinationOf(a) == destinationOf(b); got != tt.same {
			t.Errorf("%s and %s: same = %v, want %v", tt.a, tt.b, got, tt.same)
		}
	}
}

func TestClientTLSComesFromTheSDK(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(server.Close)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
	schema := parseSchema(t, selectorSchemaJSON)

	tests := []struct {
		name, jsonData string
		ok             bool
	}{
		{"unknown certificate", `{}`, false},
		{"configured CA", `{"tlsAuthWithCACert": true}`, true},
		{"CA stored but switched off", `{"tlsAuthWithCACert": false}`, false},
		{"skip verification", `{"tlsSkipVerify": true}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := instance(server.URL, tt.jsonData, map[string]string{"tlsCACert": ca})
			if err := get(newClient(t, schema, in), server.URL); (err == nil) != tt.ok {
				t.Errorf("error = %v, want success %v", err, tt.ok)
			}
		})
	}
	t.Run("CA that does not parse", func(t *testing.T) {
		in := instance(server.URL, `{"tlsAuthWithCACert": true}`, map[string]string{"tlsCACert": "fake-pem"})
		_, err := NewClient(context.Background(), schema, in)
		assertConfigError(t, err, "tls")
	})
}

func TestClientSecureSocksProxy(t *testing.T) {
	server := newRecorder(t, nil)
	schema := parseSchema(t, selectorSchemaJSON)
	in := instance(server.URL, `{"enableSecureSocksProxy": true}`, nil)

	t.Run("not available", func(t *testing.T) {
		_, err := NewClient(context.Background(), schema, in)
		assertConfigError(t, err, "jsonData.enableSecureSocksProxy")
	})
	t.Run("available", func(t *testing.T) {
		ctx := config.WithGrafanaConfig(context.Background(), config.NewGrafanaCfg(map[string]string{
			proxy.PluginSecureSocksProxyEnabled:       "true",
			proxy.PluginSecureSocksProxyAllowInsecure: "true",
			proxy.PluginSecureSocksProxyProxyAddress:  "127.0.0.1:1", // nothing listens
		}))
		client, err := NewClient(ctx, schema, in)
		if err != nil {
			t.Fatal(err)
		}
		if err := get(client, server.URL); err == nil {
			t.Error("request did not go through the proxy")
		}
	})
	if len(server.requests) != 0 {
		t.Errorf("the server was reached without the proxy")
	}
}

// Credentials in a URL would be sent in place of the configured ones, so such a
// URL is refused even for the allowed destination.
func TestClientRefusesURLsWithCredentials(t *testing.T) {
	var redirectTo string
	server := newRecorder(t, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/old" {
			http.Redirect(w, req, redirectTo, http.StatusFound)
		}
	})
	withCredentials := strings.Replace(server.URL, "://", "://fake-user:fake-password@", 1)
	redirectTo = withCredentials + "/new"
	client := newClient(t, parseSchema(t, selectorSchemaJSON), instance(server.URL, `{}`, basicSecret, basicAuth))

	for name, target := range map[string]string{
		"request made directly": withCredentials,
		"redirect":              server.URL + "/old",
	} {
		t.Run(name, func(t *testing.T) {
			var refused *DestinationError
			if err := get(client, target); !errors.As(err, &refused) {
				t.Fatalf("error = %v, want *DestinationError", err)
			}
			if strings.Contains(refused.Error(), "fake-") {
				t.Errorf("error quotes the credentials: %v", refused)
			}
		})
	}
	// Only the request that was redirected arrives.
	if len(server.requests) != 1 || server.requests[0].URL.Path != "/old" {
		t.Errorf("the server received %d requests, want the one to /old", len(server.requests))
	}
}

// Custom headers are sent even when the schema does not declare them, and only
// to the configured server.
func TestClientSendsCustomHeadersOnlyToTheEndpoint(t *testing.T) {
	other := newRecorder(t, nil)
	server := newRecorder(t, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/away" {
			http.Redirect(w, req, other.URL, http.StatusFound)
		}
	})
	client := newClient(t, schemaOf(t, tokenFields), instance(server.URL, `{"httpHeaderName1": "X-Api-Key"}`,
		map[string]string{"authToken": "fake-token", "httpHeaderValue1": "fake-key"}))

	if err := get(client, server.URL); err != nil {
		t.Fatal(err)
	}
	if got := server.requests[0].Header.Get("X-Api-Key"); got != "fake-key" {
		t.Errorf("X-Api-Key = %q", got)
	}
	for _, target := range []string{server.URL + "/away", other.URL} {
		var refused *DestinationError
		if err := get(client, target); !errors.As(err, &refused) {
			t.Errorf("%s: error = %v, want *DestinationError", target, err)
		}
	}
	if len(other.requests) != 0 {
		t.Errorf("the other server received %d requests", len(other.requests))
	}
}
