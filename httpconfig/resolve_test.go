package httpconfig

import (
	_ "embed"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/grafana/dsconfig/dsconfig"
	_ "github.com/grafana/dsconfig/dsconfig/packs"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// A schema built on the SDK field pack, with a virtual auth method selector.
//
//go:embed testdata/selector.json
var selectorSchemaJSON []byte

func parseSchema(t *testing.T, data []byte) *dsconfig.Schema {
	t.Helper()
	schema, err := dsconfig.ParseAndResolveSchemaJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	return schema
}

// instance returns settings for a data source at url.
func instance(url, jsonData string, secure map[string]string, edit ...func(*backend.DataSourceInstanceSettings)) backend.DataSourceInstanceSettings {
	in := backend.DataSourceInstanceSettings{URL: url, JSONData: []byte(jsonData), DecryptedSecureJSONData: secure}
	for _, f := range edit {
		f(&in)
	}
	return in
}

func basicAuth(in *backend.DataSourceInstanceSettings) {
	in.BasicAuthEnabled, in.BasicAuthUser = true, "fake-user"
}

var basicSecret = map[string]string{"basicAuthPassword": "fake-password"}

func TestResolve(t *testing.T) {
	const url = "http://example.test:9411"
	tests := []struct {
		name string
		in   backend.DataSourceInstanceSettings
		want Spec
	}{
		{
			name: "no auth",
			in:   instance(url, `{}`, nil),
			want: Spec{Auth: Auth{Method: MethodNone}},
		},
		{
			name: "basic auth",
			in:   instance(url, `{}`, basicSecret, basicAuth),
			want: Spec{Auth: Auth{Method: MethodBasic, Username: "fake-user", Password: newSecret("fake-password")}},
		},
		{
			name: "stored credentials are ignored when basic auth is off",
			in:   instance(url, `{}`, basicSecret, func(in *backend.DataSourceInstanceSettings) { in.BasicAuthUser = "fake-user" }),
			want: Spec{Auth: Auth{Method: MethodNone}},
		},
		{
			name: "timeout as a number",
			in:   instance(url, `{"timeout": 5}`, nil),
			want: Spec{Auth: Auth{Method: MethodNone}, RequestTimeout: 5 * time.Second},
		},
		{
			name: "timeout as a numeric string",
			in:   instance(url, `{"timeout": "7"}`, nil),
			want: Spec{Auth: Auth{Method: MethodNone}, RequestTimeout: 7 * time.Second},
		},
		{
			name: "zero timeout means the default",
			in:   instance(url, `{"timeout": 0}`, nil),
			want: Spec{Auth: Auth{Method: MethodNone}},
		},
		{
			name: "skip TLS verification",
			in:   instance(url, `{"tlsSkipVerify": true}`, nil),
			want: Spec{Auth: Auth{Method: MethodNone}, TLS: TLS{InsecureSkipVerify: true}},
		},
		{
			name: "headers in index order, past a gap",
			in: instance(url, `{"httpHeaderName10": "X-Ten", "httpHeaderName2": "X-Two", "httpHeaderName4": ""}`,
				map[string]string{"httpHeaderValue2": "two", "httpHeaderValue10": "ten", "httpHeaderValue3": "left over"}),
			want: Spec{Auth: Auth{Method: MethodNone}, Headers: []Header{
				{Name: "X-Two", Value: newSecret("two")}, {Name: "X-Ten", Value: newSecret("ten")},
			}},
		},
		{
			name: "settings unrelated to the connection are left alone",
			in: instance(url, `{"nodeGraph": {"enabled": true}, "enableSecureSocksProxy": true, "keepCookies": []}`,
				map[string]string{"secureSocksProxyPassword": "fake-password"}),
			want: Spec{Auth: Auth{Method: MethodNone}},
		},
	}
	schema := parseSchema(t, selectorSchemaJSON)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Resolve(schema, tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if got.BaseURL.String() != url {
				t.Errorf("BaseURL = %v", got.BaseURL)
			}
			got.BaseURL = nil
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Spec = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestResolveRefuses(t *testing.T) {
	const url = "http://example.test:9411"
	tests := []struct {
		name  string
		in    backend.DataSourceInstanceSettings
		field string
	}{
		{"no base URL", instance("", `{}`, nil), "endpoint.baseUrl"},
		{"relative base URL", instance("example.test/api", `{}`, nil), "root.url"},
		{"base URL with another scheme", instance("file:///etc/hosts", `{}`, nil), "root.url"},
		{"base URL with credentials", instance("http://u:fake-password@example.test", `{}`, nil), "root.url"},
		{"unparsable base URL", instance("http://fake-password@[", `{}`, nil), "root.url"},
		{"forward OAuth", instance(url, `{"oauthPassThru": true}`, nil), "jsonData.oauthPassThru"},
		{"basic auth and forward OAuth", instance(url, `{"oauthPassThru": true}`, basicSecret, basicAuth), "jsonData.oauthPassThru"},
		{"SigV4", instance(url, `{"sigV4Auth": true}`, nil), "jsonData.sigV4Auth"},
		{"basic auth without a password", instance(url, `{}`, nil, basicAuth), "auth.basic"},
		{"basic auth set in jsonData only", instance(url, `{"basicAuth": true}`, nil), "jsonData.basicAuth"},
		{"legacy user field", instance(url, `{}`, nil, func(in *backend.DataSourceInstanceSettings) { in.User = "fake-user" }), "root.user"},
		{"flag as a string", instance(url, `{"tlsAuth": "true"}`, nil), "jsonData.tlsAuth"},
		{"null string", instance(url, `{"serverName": null}`, nil), "jsonData.serverName"},
		{"jsonData not an object", instance(url, `[]`, nil), "jsonData"},
		{"negative timeout", instance(url, `{"timeout": -1}`, nil), "jsonData.timeout"},
		{"fractional timeout", instance(url, `{"timeout": 1.5}`, nil), "jsonData.timeout"},
		{"timeout that is not a number", instance(url, `{"timeout": "soon"}`, nil), "jsonData.timeout"},
		{"huge timeout", instance(url, `{"timeout": 1e300}`, nil), "jsonData.timeout"},
		{"cookies to forward", instance(url, `{"keepCookies": ["session"]}`, nil), "jsonData.keepCookies"},
		{"client TLS without a key", instance(url, `{"tlsAuth": true}`, map[string]string{"tlsClientCert": "pem"}), "secureJsonData.tlsClientKey"},
		{"CA flag without a certificate", instance(url, `{"tlsAuthWithCACert": true}`, nil), "secureJsonData.tlsCACert"},
		{"header without a value", instance(url, `{"httpHeaderName1": "X-Key"}`, nil), "jsonData.httpHeaderName1"},
		{"header without a name", instance(url, `{"httpHeaderName1": ""}`, map[string]string{"httpHeaderValue1": "fake-key"}), "jsonData.httpHeaderName1"},
		{"invalid header value", instance(url, `{"httpHeaderName1": "X-Key"}`, map[string]string{"httpHeaderValue1": "fake\r\nkey"}), "jsonData.httpHeaderName1"},
		{"header name that is not a string", instance(url, `{"httpHeaderName1": 1}`, nil), "jsonData.httpHeaderName1"},
		{
			"custom Authorization with basic auth",
			instance(url, `{"httpHeaderName1": "Authorization"}`, map[string]string{"basicAuthPassword": "fake-password", "httpHeaderValue1": "fake-custom"}, basicAuth),
			"jsonData.httpHeaderName1",
		},
		{
			"custom Authorization in another case with basic auth",
			instance(url, `{"httpHeaderName2": "aUTHORIZATION"}`, map[string]string{"basicAuthPassword": "fake-password", "httpHeaderValue2": "fake-custom"}, basicAuth),
			"jsonData.httpHeaderName2",
		},
	}
	schema := parseSchema(t, selectorSchemaJSON)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Resolve(schema, tt.in)
			assertConfigError(t, err, tt.field)
		})
	}
}

// assertConfigError checks the error names the field and quotes no secret.
func assertConfigError(t *testing.T, err error, field string) {
	t.Helper()
	var configErr *ConfigError
	if !errors.As(err, &configErr) {
		t.Fatalf("error = %v, want *ConfigError", err)
	}
	if configErr.Field != field {
		t.Errorf("Field = %q, want %q (%v)", configErr.Field, field, err)
	}
	if strings.Contains(err.Error(), "fake-") {
		t.Errorf("error quotes a value: %v", err)
	}
}

// schemaOf returns a schema with a root.url base URL and the given extra fields.
func schemaOf(t *testing.T, fields string) *dsconfig.Schema {
	t.Helper()
	return parseSchema(t, []byte(`{"schemaVersion": "v1", "pluginType": "t", "pluginName": "T", "fields": [
		{"id": "url", "key": "url", "valueType": "string", "target": "root", "role": "endpoint.baseUrl"}`+fields+`]}`))
}

func TestResolveRefusesBySchema(t *testing.T) {
	const url = "http://example.test"
	tests := []struct {
		name, fields, jsonData, field string
		secure                        map[string]string
	}{
		{
			name:   "secret without a role",
			fields: `,{"id": "k", "key": "apiToken", "valueType": "string", "target": "secureJsonData"}`,
			secure: map[string]string{"apiToken": "fake-token"}, field: "secureJsonData.apiToken",
		},
		{
			name:     "connection role this package does not read",
			fields:   `,{"id": "p", "key": "port", "valueType": "number", "target": "jsonData", "role": "endpoint.port"}`,
			jsonData: `{"port": 9000}`, field: "jsonData.port",
		},
		{
			name:     "stored auth selector",
			fields:   `,{"id": "m", "key": "auth_method", "valueType": "string", "target": "jsonData", "role": "auth.discriminator"}`,
			jsonData: `{"auth_method": "bearerToken"}`, field: "jsonData.auth_method",
		},
		{
			name: "selector that writes something other than auth flags",
			fields: `,{"id": "v", "key": "authMethod", "valueType": "string", "kind": "virtual", "role": "auth.discriminator",
				"effects": [{"when": "value == 'x'", "set": {"url": "x"}}]}`,
			field: "v",
		},
		{
			name:     "CA certificate under a key the SDK does not read",
			fields:   `,{"id": "c", "key": "sslRootCert", "valueType": "string", "target": "jsonData", "role": "tls.caCert"}`,
			jsonData: `{"sslRootCert": "/etc/ca.pem"}`, field: "jsonData.sslRootCert",
		},
		{
			name: "two values for one role",
			fields: `,{"id": "a", "key": "timeout", "valueType": "number", "target": "jsonData", "role": "transport.timeoutSeconds"},
				{"id": "b", "key": "timeoutInSeconds", "valueType": "number", "target": "jsonData", "role": "transport.timeoutSeconds"}`,
			jsonData: `{"timeout": 1, "timeoutInSeconds": 2}`, field: "jsonData.timeoutInSeconds",
		},
		{
			name: "query parameters in indexed pairs",
			fields: `,{"id": "q", "key": "queryParams", "valueType": "array", "target": "jsonData", "role": "http.query",
				"item": {"valueType": "object"}, "storage": {"type": "indexedPair",
				"key": {"target": "jsonData", "pattern": "queryName{index}"},
				"value": {"target": "secureJsonData", "pattern": "queryValue{index}"}}}`,
			jsonData: `{"queryName1": "key"}`, secure: map[string]string{"queryValue1": "fake-key"}, field: "jsonData.queryName1",
		},
		{
			name: "header below the start index",
			fields: `,{"id": "h", "key": "headers", "valueType": "array", "target": "jsonData", "role": "http.header",
				"item": {"valueType": "object"}, "storage": {"type": "indexedPair", "startIndex": 1,
				"key": {"target": "jsonData", "pattern": "headerName{index}"},
				"value": {"target": "secureJsonData", "pattern": "headerValue{index}"}}}`,
			jsonData: `{"headerName0": "X-Key"}`, secure: map[string]string{"headerValue0": "fake-key"}, field: "jsonData.headerName0",
		},
		{
			name:     "header under an index the SDK does not read",
			jsonData: `{"httpHeaderName0": "X-Key"}`, secure: map[string]string{"httpHeaderValue0": "fake-key"},
			field: "jsonData.httpHeaderName0",
		},
		{
			name:     "timeout the schema does not declare",
			jsonData: `{"timeout": 5}`, field: "jsonData.timeout",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Resolve(schemaOf(t, tt.fields), instance(url, tt.jsonData, tt.secure))
			assertConfigError(t, err, tt.field)
		})
	}
}

func TestResolveNeedsAResolvedSchema(t *testing.T) {
	unresolved := &dsconfig.Schema{BaseFields: []dsconfig.BaseFieldRef{{From: dsconfig.PackPluginSDKSettings}}}
	for _, schema := range []*dsconfig.Schema{nil, unresolved} {
		_, err := Resolve(schema, instance("http://example.test", `{}`, nil))
		assertConfigError(t, err, "schema")
	}
}

func TestResolveCustomHeaders(t *testing.T) {
	ownKeys := `,{"id": "h", "key": "headers", "valueType": "array", "target": "jsonData", "role": "http.header",
		"item": {"valueType": "object"}, "storage": {"type": "indexedPair",
		"key": {"target": "jsonData", "pattern": "headerName{index}"},
		"value": {"target": "secureJsonData", "pattern": "headerValue{index}"}}}`
	sdkSecret := `,{"id": "s", "key": "httpHeaderValue1", "valueType": "string", "target": "secureJsonData"}`
	one := []Header{{Name: "X-One", Value: newSecret("one")}}
	tests := []struct {
		name, fields, jsonData string
		secure                 map[string]string
		want                   []Header
	}{
		{
			name:     "the schema declares none",
			jsonData: `{"httpHeaderName1": "X-One"}`, secure: map[string]string{"httpHeaderValue1": "one"},
			want: one,
		},
		{
			name: "the schema declares only the value's storage key", fields: sdkSecret,
			jsonData: `{"httpHeaderName1": "X-One"}`, secure: map[string]string{"httpHeaderValue1": "one"},
			want: one,
		},
		{
			name: "declared under other keys, with SDK pairs as well", fields: ownKeys,
			jsonData: `{"headerName0": "X-Own", "httpHeaderName1": "X-One"}`,
			secure:   map[string]string{"headerValue0": "own", "httpHeaderValue1": "one"},
			want:     append([]Header{{Name: "X-Own", Value: newSecret("own")}}, one...),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Resolve(schemaOf(t, tt.fields), instance("http://example.test", tt.jsonData, tt.secure))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Headers, tt.want) {
				t.Errorf("Headers = %v, want %v", got.Headers, tt.want)
			}
		})
	}
}

func TestResolveRefusesCustomAuthorizationWithBearerAuth(t *testing.T) {
	for _, name := range []string{"Authorization", "authorization", "AUTHORIZATION"} {
		t.Run(name, func(t *testing.T) {
			in := instance("http://example.test", `{"httpHeaderName1": "`+name+`"}`,
				map[string]string{"authToken": "fake-token", "httpHeaderValue1": "fake-custom"})
			_, err := Resolve(schemaOf(t, tokenFields), in)
			assertConfigError(t, err, "jsonData.httpHeaderName1")
		})
	}
}

// Headers that change routing or framing are refused with any auth method.
func TestResolveRefusesReservedHeaders(t *testing.T) {
	for _, name := range []string{
		"Host", "host", "Content-Length", "Transfer-Encoding", "Trailer", "Connection",
		"Keep-Alive", "Upgrade", "TE", "Proxy-Authorization", "Proxy-Connection",
	} {
		t.Run(name, func(t *testing.T) {
			in := instance("http://example.test", `{"httpHeaderName1": "`+name+`"}`,
				map[string]string{"httpHeaderValue1": "fake-value"})
			_, err := Resolve(schemaOf(t, ""), in)
			assertConfigError(t, err, "jsonData.httpHeaderName1")
		})
	}
}

// A schema with one auth method and no selector, shaped like a token API.
const tokenFields = `,{"id": "t", "key": "authToken", "valueType": "string", "target": "secureJsonData", "role": "auth.bearer.token"}`

func TestResolveSoleAuthMethod(t *testing.T) {
	const url = "http://example.test"
	userAndPassword := `,{"id": "n", "key": "username", "valueType": "string", "target": "jsonData", "role": "auth.basic.username"},
		{"id": "w", "key": "password", "valueType": "string", "target": "secureJsonData", "role": "auth.basic.password"}`
	tests := []struct {
		name, fields, jsonData string
		secure                 map[string]string
		want                   Auth
	}{
		{
			name: "bearer token", fields: tokenFields, secure: map[string]string{"authToken": "fake-token"},
			want: Auth{Method: MethodBearer, Token: newSecret("fake-token")},
		},
		{
			name: "basic without a flag", fields: userAndPassword, jsonData: `{"username": "fake-user"}`,
			secure: map[string]string{"password": "fake-password"},
			want:   Auth{Method: MethodBasic, Username: "fake-user", Password: newSecret("fake-password")},
		},
		{name: "no auth fields", want: Auth{Method: MethodNone}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Resolve(schemaOf(t, tt.fields), instance(url, tt.jsonData, tt.secure))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Auth, tt.want) {
				t.Errorf("Auth = %#v, want %#v", got.Auth, tt.want)
			}
		})
	}
}

func TestResolveRefusesSoleAuthMethod(t *testing.T) {
	const url = "http://example.test"
	tests := []struct {
		name, fields, field string
		secure              map[string]string
	}{
		{name: "missing token", fields: tokenFields, field: "auth.bearer.token"},
		{
			name: "token with a line break", fields: tokenFields,
			secure: map[string]string{"authToken": "fake-token\n"}, field: "secureJsonData.authToken",
		},
		{
			name:   "one method this package does not support",
			fields: `,{"id": "k", "key": "apiKey", "valueType": "string", "target": "secureJsonData", "role": "auth.apiKey.value"}`,
			field:  "schema",
		},
		{
			name:   "two methods and nothing to choose between them",
			fields: tokenFields + `,{"id": "k", "key": "apiKey", "valueType": "string", "target": "secureJsonData", "role": "auth.apiKey.value"}`,
			secure: map[string]string{"authToken": "fake-token"}, field: "schema",
		},
		{
			name:   "token while the flagged method is off",
			fields: tokenFields + `,{"id": "b", "key": "basicAuth", "valueType": "boolean", "target": "root", "role": "auth.basic.enabled"}`,
			secure: map[string]string{"authToken": "fake-token"}, field: "secureJsonData.authToken",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Resolve(schemaOf(t, tt.fields), instance(url, `{}`, tt.secure))
			assertConfigError(t, err, tt.field)
		})
	}
}

func TestResolveBaseURLDefault(t *testing.T) {
	schema := parseSchema(t, []byte(`{"schemaVersion": "v1", "pluginType": "t", "pluginName": "T", "fields": [
		{"id": "url", "key": "url", "valueType": "string", "target": "jsonData", "role": "endpoint.baseUrl",
		 "defaultValue": "https://example.test"}]}`))
	for jsonData, want := range map[string]string{
		`{}`:                              "https://example.test",
		`{"url": ""}`:                     "https://example.test",
		`{"url": "http://self.hosted:1"}`: "http://self.hosted:1",
	} {
		spec, err := Resolve(schema, instance("", jsonData, nil))
		if err != nil {
			t.Fatal(err)
		}
		if got := spec.BaseURL.String(); got != want {
			t.Errorf("%s: BaseURL = %q, want %q", jsonData, got, want)
		}
	}
}

// A root URL that the schema does not read must not be dropped in favour of the
// default.
func TestResolveRefusesAnUnreadRootURL(t *testing.T) {
	schema := parseSchema(t, []byte(`{"schemaVersion": "v1", "pluginType": "t", "pluginName": "T", "fields": [
		{"id": "url", "key": "url", "valueType": "string", "target": "jsonData", "role": "endpoint.baseUrl",
		 "defaultValue": "https://example.test"}]}`))
	_, err := Resolve(schema, instance("http://self.hosted", `{}`, nil))
	assertConfigError(t, err, "root.url")
}
