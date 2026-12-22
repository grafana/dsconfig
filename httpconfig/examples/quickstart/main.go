// Command quickstart builds an HTTP client for an example data source and sends
// requests with it, against local test servers. All credentials are fake.
//
//	cd httpconfig && GOWORK=off go run ./examples/quickstart
package main

import (
	_ "embed"

	"github.com/grafana/dsconfig/httpconfig/examples/internal/demo"
)

//go:embed dsconfig.json
var schemaJSON []byte

var scenario = demo.Scenario{
	Schema:   schemaJSON,
	Settings: map[string]any{"timeout": 5},
	TokenKey: "apiToken",
	Path:     "v1/items",
	Response: `[{"name":"example-item"}]`,
}

func main() { demo.Main(scenario) }
