package main

import (
	"context"
	"strings"
	"testing"
)

func TestSentry(t *testing.T) {
	var out strings.Builder
	if err := run(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "200 OK [{\"slug\":\"example-project\"}]\n"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
}
