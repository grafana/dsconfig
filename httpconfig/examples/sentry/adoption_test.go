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

// The schema declares neither custom headers nor a root URL, so configuring one
// is an error rather than a setting that is silently dropped.
func TestUndeclaredSettingsAreRefused(t *testing.T) {
	header := instance(`{"httpHeaderName1": "X-Api-Key"}`)
	header.DecryptedSecureJSONData["httpHeaderValue1"] = "fake-key"
	rootURL := instance(`{}`)
	rootURL.URL = "http://self.hosted.test"

	tests := map[string]struct {
		in    backend.DataSourceInstanceSettings
		field string
	}{
		"custom header": {header, "jsonData.httpHeaderName1"},
		"root URL":      {rootURL, "root.url"},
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
