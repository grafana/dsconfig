package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/grafana/dsconfig/dsconfig"
	"github.com/grafana/dsconfig/httpconfig"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// These tests pin what a Sentry-shaped data source gets from httpconfig, so that
// each difference to check before adoption is deliberate.

func schema(t *testing.T) *dsconfig.Schema {
	t.Helper()
	s, err := dsconfig.ParseAndResolveSchemaJSON(schemaJSON)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func instance(jsonData string) backend.DataSourceInstanceSettings {
	return backend.DataSourceInstanceSettings{
		JSONData:                []byte(jsonData),
		DecryptedSecureJSONData: map[string]string{"authToken": "fake-token"},
	}
}

func newClient(t *testing.T, in backend.DataSourceInstanceSettings) *http.Client {
	t.Helper()
	client, err := httpconfig.NewClient(context.Background(), schema(t), in)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestDefaultURL(t *testing.T) {
	spec, err := httpconfig.Resolve(schema(t), instance(`{"orgSlug": "example-org"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := spec.BaseURL.String(); got != "https://sentry.io" {
		t.Errorf("BaseURL = %q", got)
	}
}

func TestZeroTimeoutGetsTheDefault(t *testing.T) {
	if got := newClient(t, instance(`{"timeout": 0}`)).Timeout; got != 30*time.Second {
		t.Errorf("Timeout = %v, want 30s", got)
	}
}

// A root URL, which the schema does not declare, is an error rather than a
// setting that is silently dropped. So is a custom Authorization header, which
// would replace the token.
func TestSettingsThatAreRefused(t *testing.T) {
	authorization := instance(`{"httpHeaderName1": "Authorization"}`)
	authorization.DecryptedSecureJSONData["httpHeaderValue1"] = "fake-custom"
	rootURL := instance(`{}`)
	rootURL.URL = "http://self.hosted.test"

	tests := map[string]struct {
		in    backend.DataSourceInstanceSettings
		field string
	}{
		"custom Authorization header": {authorization, "jsonData.httpHeaderName1"},
		"root URL":                    {rootURL, "root.url"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := httpconfig.NewClient(context.Background(), schema(t), tt.in)
			var configErr *httpconfig.ConfigError
			if !errors.As(err, &configErr) || configErr.Field != tt.field {
				t.Errorf("error = %v, want *ConfigError for %s", err, tt.field)
			}
		})
	}
}

// Custom headers are sent although the schema does not declare them, next to the
// one Authorization header for the token.
func TestCustomHeadersAreSent(t *testing.T) {
	var got http.Header
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
	}))
	t.Cleanup(server.Close)

	in := instance(`{"url": "` + server.URL + `", "httpHeaderName1": "X-Api-Key", "httpHeaderName2": "X-Tenant"}`)
	in.DecryptedSecureJSONData["httpHeaderValue1"] = "fake-key"
	in.DecryptedSecureJSONData["httpHeaderValue2"] = "fake-tenant"
	res, err := newClient(t, in).Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()

	for name, want := range map[string]string{
		"X-Api-Key":     "fake-key",
		"X-Tenant":      "fake-tenant",
		"Authorization": "Bearer fake-token",
	} {
		if values := got.Values(name); len(values) != 1 || values[0] != want {
			t.Errorf("%s = %q, want one %q", name, values, want)
		}
	}
}

// A plugin that still adds Authorization itself sends one header, not two.
func TestOneAuthorizationHeader(t *testing.T) {
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = r.Header.Values("Authorization")
	}))
	t.Cleanup(server.Close)

	req, err := http.NewRequest(http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer fake-own-token")
	res, err := newClient(t, instance(`{"url": "`+server.URL+`"}`)).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()

	if len(got) != 1 || got[0] != "Bearer fake-token" {
		t.Errorf("Authorization = %q", got)
	}
}
