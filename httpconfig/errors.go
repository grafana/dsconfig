package httpconfig

import "fmt"

// ConfigError reports settings or a schema that cannot be turned into a client.
// It names the field and never includes its value.
type ConfigError struct {
	Field  string
	Reason string
}

func (e *ConfigError) Error() string {
	return fmt.Sprintf("httpconfig: %s: %s", e.Field, e.Reason)
}

// DestinationError reports a request the destination guard refused: one to
// anywhere other than the configured endpoint, or one whose URL carries
// credentials. The request is not sent.
type DestinationError struct {
	// Destination is the refused scheme, host and port.
	Destination string
	// Reason says why, where the destination alone does not.
	Reason string
}

func (e *DestinationError) Error() string {
	msg := "httpconfig: destination not allowed: " + e.Destination
	if e.Reason != "" {
		msg += ": " + e.Reason
	}
	return msg
}

func configErrorf(field, format string, args ...any) error {
	return &ConfigError{Field: field, Reason: fmt.Sprintf(format, args...)}
}
