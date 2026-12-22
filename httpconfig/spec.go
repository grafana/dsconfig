package httpconfig

import (
	"net/url"
	"time"
)

// Method is an authentication method.
type Method string

// Supported authentication methods.
const (
	MethodNone   Method = "none"
	MethodBasic  Method = "basic"
	MethodBearer Method = "bearer"
)

// Spec is what a client is built from, resolved from a schema and settings.
type Spec struct {
	BaseURL *url.URL
	Auth    Auth
	TLS     TLS
	// RequestTimeout is zero when not configured, meaning the SDK default.
	RequestTimeout time.Duration
	Headers        []Header
}

// Auth is the method and the credentials it uses.
type Auth struct {
	Method   Method
	Username string
	Password Secret
	Token    Secret // bearer
}

// TLS holds the TLS choices a caller should be able to see. Certificates are
// applied by the SDK from its own settings keys.
type TLS struct {
	InsecureSkipVerify bool
}

// Header is a custom header sent with every request.
type Header struct {
	Name  string
	Value Secret
}
