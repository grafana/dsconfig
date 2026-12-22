package httpconfig

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestSecretIsRedacted(t *testing.T) {
	const value = "fake-password"
	spec := Spec{
		Auth:    Auth{Method: MethodBasic, Password: newSecret(value)},
		Headers: []Header{{Name: "X-Api-Key", Value: newSecret(value)}},
	}
	marshalled, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	var logged strings.Builder
	slog.New(slog.NewJSONHandler(&logged, nil)).Info("spec", "spec", spec)
	slog.New(slog.NewTextHandler(&logged, nil)).Info("spec", "spec", spec)

	// fmt cannot call methods on an unexported field.
	hidden := struct{ spec Spec }{spec}
	tests := map[string]string{
		"unexported field": fmt.Sprintf("%v %+v %#v", hidden, hidden, hidden),
		"%v":               fmt.Sprintf("%v", spec),
		"%+v":              fmt.Sprintf("%+v", spec),
		"%#v":              fmt.Sprintf("%#v", spec),
		"%s":               fmt.Sprintf("%s", spec.Auth.Password),
		"%q":               fmt.Sprintf("%q", spec.Auth.Password),
		"%x":               fmt.Sprintf("%x", spec.Auth.Password),
		"%d":               fmt.Sprintf("%d", spec.Auth.Password),
		"json":             string(marshalled),
		"slog":             logged.String(),
		"String":           spec.Auth.Password.String(),
	}
	for name, out := range tests {
		t.Run(name, func(t *testing.T) {
			if strings.Contains(out, value) || strings.Contains(out, fmt.Sprintf("%x", value)) {
				t.Errorf("secret printed: %s", out)
			}
		})
	}
	if got := spec.Auth.Password.Reveal(); got != value {
		t.Errorf("Reveal() = %q", got)
	}
}
