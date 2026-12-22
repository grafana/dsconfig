// Package httpconfig builds an HTTP client from a data source instance's
// settings and its dsconfig schema, reading fields by role rather than by
// storage key. It builds on the plugin SDK's httpclient package.
//
// A connection setting it cannot apply is a configuration error.
package httpconfig
