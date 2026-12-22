// Command sentry builds an HTTP client for a Sentry-shaped data source and sends
// requests with it, against local test servers. All credentials are fake.
//
//	cd httpconfig && GOWORK=off go run ./examples/sentry
package main

import (
	_ "embed"

	"github.com/grafana/dsconfig/httpconfig/examples/internal/demo"
)

//go:embed dsconfig.json
var schemaJSON []byte

var scenario = demo.Scenario{
	Schema:   schemaJSON,
	Settings: map[string]any{"orgSlug": "example-org", "timeout": 5},
	TokenKey: "authToken",
	Path:     "api/0/organizations/example-org/projects/",
	Response: `[{"slug":"example-project"}]`,
}

func main() { demo.Main(scenario) }
