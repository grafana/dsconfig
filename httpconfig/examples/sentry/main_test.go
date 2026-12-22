package main

import (
	"context"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	var out strings.Builder
	if err := run(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"method=bearer token=[redacted]",
		`200 OK [{"slug":"example-project"}]`,
		"destination not allowed",
		"requests received by the other host: 0",
		"root.basicAuth: is configured but cannot be applied",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), fakeToken) {
		t.Errorf("output shows the token:\n%s", out.String())
	}
}
