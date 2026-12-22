// Package httpconfig builds an HTTP client from a data source instance's
// settings and its dsconfig schema, reading fields by role rather than by
// storage key. It builds on the plugin SDK's httpclient package.
//
// This is an early version: see docs/http-client-from-schema.md for what it
// covers. Anything it cannot apply is a configuration error.
package httpconfig
