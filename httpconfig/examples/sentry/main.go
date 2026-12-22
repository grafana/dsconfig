// Command sentry walks through the flow from a Sentry-shaped dsconfig.json and
// instance settings to requests, against local test servers. All credentials are
// fake.
//
//	cd httpconfig && GOWORK=off go run ./examples/sentry
package main

import (
	"context"
	_ "embed"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"

	"github.com/grafana/dsconfig/dsconfig"
	"github.com/grafana/dsconfig/httpconfig"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

//go:embed dsconfig.json
var schemaJSON []byte

const fakeToken = "fake-sentry-token"

func main() {
	if err := run(context.Background(), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, out io.Writer) error {
	printf := func(format string, args ...any) { _, _ = fmt.Fprintf(out, format, args...) }

	// A stand-in for a different host. It must never be reached.
	reached := 0
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached++ }))
	defer other.Close()
	otherURL := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)

	// A stand-in for Sentry.
	sentry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("Authorization") != "Bearer "+fakeToken:
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/moved":
			http.Redirect(w, r, otherURL, http.StatusFound)
		default:
			_, _ = io.WriteString(w, `[{"slug":"example-project"}]`)
		}
	}))
	defer sentry.Close()

	// 1. The schema the plugin embeds.
	schema, err := dsconfig.ParseAndResolveSchemaJSON(schemaJSON)
	if err != nil {
		return err
	}
	printf("1. schema   %s, %d fields\n", schema.PluginName, len(schema.Fields))

	// 2. What Grafana hands the plugin for one instance.
	settings := backend.DataSourceInstanceSettings{
		Type:                    schema.PluginType,
		JSONData:                []byte(fmt.Sprintf(`{"url": %q, "orgSlug": "example-org", "timeout": 5}`, sentry.URL)),
		DecryptedSecureJSONData: map[string]string{"authToken": fakeToken},
	}
	printf("2. settings jsonData %s\n", settings.JSONData)

	// 3. Schema and settings resolve to a typed spec. Secrets do not print.
	spec, err := httpconfig.Resolve(schema, settings)
	if err != nil {
		return err
	}
	printf("3. spec     baseURL=%s method=%s token=%v timeout=%s\n",
		spec.BaseURL, spec.Auth.Method, spec.Auth.Token, spec.RequestTimeout)

	// 4. The client. The plugin builds URLs and sends requests as usual.
	client, err := httpconfig.NewClient(ctx, schema, settings)
	if err != nil {
		return err
	}
	res, err := client.Get(spec.BaseURL.JoinPath("api/0/organizations/example-org/projects/").String())
	if err != nil {
		return err
	}
	body, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		return err
	}
	printf("4. request  %s %s\n", res.Status, body)

	// 5. A redirect to another host is refused before anything is sent.
	res, err = client.Get(spec.BaseURL.JoinPath("moved").String())
	if err == nil {
		_ = res.Body.Close()
		return fmt.Errorf("the redirect was followed")
	}
	printf("5. redirect %v\n            requests received by the other host: %d\n", err, reached)

	// 6. A setting that cannot be applied stops the client being built.
	settings.BasicAuthEnabled = true
	_, err = httpconfig.NewClient(ctx, schema, settings)
	printf("6. refused  %v\n", err)
	return nil
}
