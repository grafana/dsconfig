package httpconfig

import (
	"fmt"
	"io"
)

const redacted = "[redacted]"

// Secret holds a sensitive value. It prints and marshals as "[redacted]".
//
// The value sits behind a pointer, which fmt does not follow when it cannot call
// Format, as with an unexported struct field.
type Secret struct{ v *string }

func newSecret(v string) Secret { return Secret{&v} }

// Reveal returns the value.
func (s Secret) Reveal() string {
	if s.v == nil {
		return ""
	}
	return *s.v
}

// String implements fmt.Stringer.
func (Secret) String() string { return redacted }

// Format implements fmt.Formatter, so that no verb prints the value.
func (Secret) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, redacted) }

// MarshalText implements encoding.TextMarshaler, which JSON also uses.
func (Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }
