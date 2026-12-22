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

// DestinationError reports a request to anywhere other than the configured
// endpoint. The request is not sent.
type DestinationError struct {
	// Destination is the refused scheme, host and port.
	Destination string
}

func (e *DestinationError) Error() string {
	return "httpconfig: destination not allowed: " + e.Destination
}

func configErrorf(field, format string, args ...any) error {
	return &ConfigError{Field: field, Reason: fmt.Sprintf(format, args...)}
}
