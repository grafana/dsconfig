// Command sentry builds an HTTP client for a Sentry-shaped data source and sends
// a request with it, to a local test server. All credentials are fake.
//
//	cd httpconfig && GOWORK=off go run ./examples/sentry
package main

import (
	"context"
	_ "embed"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"

	"github.com/grafana/dsconfig/dsconfig"
	"github.com/grafana/dsconfig/httpconfig"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

//go:embed dsconfig.json
var schemaJSON []byte

func main() {
	if err := run(context.Background(), os.Stdout); err != nil {
		log.Fatal(err)
	}
}

// run sends one request to a stand-in for the Sentry API and writes the answer
// to out.
func run(ctx context.Context, out io.Writer) error {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fake-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `[{"slug":"example-project"}]`)
	}))
	defer api.Close()

	schema, err := dsconfig.ParseAndResolveSchemaJSON(schemaJSON)
	if err != nil {
		return err
	}
	client, err := httpconfig.NewClient(ctx, schema, backend.DataSourceInstanceSettings{
		JSONData:                []byte(`{"url": "` + api.URL + `", "orgSlug": "example-org", "timeout": 5}`),
		DecryptedSecureJSONData: map[string]string{"authToken": "fake-token"},
	})
	if err != nil {
		return err
	}
	res, err := client.Get(api.URL + "/api/0/organizations/example-org/projects/")
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%s %s\n", res.Status, body)
	return err
}
