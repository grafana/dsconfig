package main

import (
	"context"
	"strings"
	"testing"

	"github.com/grafana/dsconfig/httpconfig/examples/internal/demo"
)

func TestQuickstart(t *testing.T) {
	var out strings.Builder
	if err := demo.Run(context.Background(), &out, scenario); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"method=bearer token=[redacted] timeout=5s",
		`200 OK [{"name":"example-item"}]`,
		"destination not allowed",
		"requests received by the other host: 0",
		"root.basicAuth: is configured but cannot be applied",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), demo.Token) {
		t.Errorf("output shows the token:\n%s", out.String())
	}
}
