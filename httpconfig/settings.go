package httpconfig

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/grafana/dsconfig/dsconfig"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// JSON types of the jsonData keys the SDK reads. They are checked before the SDK
// sees them, so a wrong type is a configuration error that names the key.
const (
	jsonString = "string"
	jsonBool   = "boolean"
	jsonNumber = "number"
)

var sdkKeyTypes = map[string]string{
	"access":                    jsonString,
	"url":                       jsonString,
	"basicAuthUser":             jsonString,
	"serverName":                jsonString,
	"secureSocksProxyUsername":  jsonString,
	"basicAuth":                 jsonBool,
	"oauthPassThru":             jsonBool,
	"sigV4Auth":                 jsonBool,
	"tlsAuth":                   jsonBool,
	"tlsAuthWithCACert":         jsonBool,
	"tlsSkipVerify":             jsonBool,
	"enableSecureSocksProxy":    jsonBool,
	"dialTimeout":               jsonNumber,
	"keepAlive":                 jsonNumber,
	"httpKeepAlive":             jsonNumber,
	"httpTLSHandshakeTimeout":   jsonNumber,
	"httpExpectContinueTimeout": jsonNumber,
	"httpMaxConnsPerHost":       jsonNumber,
	"httpMaxIdleConns":          jsonNumber,
	"httpMaxIdleConnsPerHost":   jsonNumber,
	"httpIdleConnTimeout":       jsonNumber,
}

var headerNameKey = regexp.MustCompile(`^httpHeaderName\d+$`)

// settings reads the stored values of an instance.
type settings struct {
	in       backend.DataSourceInstanceSettings
	jsonData map[string]any
}

func readSettings(in backend.DataSourceInstanceSettings) (settings, error) {
	s := settings{in: in}
	if len(in.JSONData) > 0 {
		if err := json.Unmarshal(in.JSONData, &s.jsonData); err != nil {
			return s, configErrorf("jsonData", "is not a JSON object")
		}
	}
	for key, value := range s.jsonData {
		want := sdkKeyTypes[key]
		if headerNameKey.MatchString(key) {
			want = jsonString
		}
		if want != "" && !hasJSONType(value, want) {
			return s, configErrorf("jsonData."+key, "must be a %s", want)
		}
	}
	return s, nil
}

func hasJSONType(value any, want string) bool {
	var ok bool
	switch want {
	case jsonString:
		_, ok = value.(string)
	case jsonBool:
		_, ok = value.(bool)
	case jsonNumber:
		_, ok = value.(float64)
	}
	return ok
}

// lookup returns the stored value of a storage field, or nil.
func (s settings) lookup(f dsconfig.ConfigField) any {
	if f.Target == nil {
		return nil
	}
	switch *f.Target {
	case dsconfig.RootTarget:
		return s.root(f.Key)
	case dsconfig.SecureJSONTarget:
		return s.secure(f.Key)
	case dsconfig.JSONDataTarget:
		object := s.jsonData
		if f.Section != "" {
			for _, part := range strings.Split(f.Section, ".") {
				object, _ = object[part].(map[string]any)
			}
		}
		return object[f.Key]
	}
	return nil
}

func (s settings) secure(key string) string {
	return s.in.DecryptedSecureJSONData[key]
}

// root returns a top-level setting. Keys the SDK does not pass to plugins have
// no value.
func (s settings) root(key string) any {
	switch key {
	case "url":
		return s.in.URL
	case "user":
		return s.in.User
	case "database":
		return s.in.Database
	case "basicAuth":
		return s.in.BasicAuthEnabled
	case "basicAuthUser":
		return s.in.BasicAuthUser
	}
	return nil
}

// at returns the value at a "target.key" path, declared by a schema or not.
func (s settings) at(path string) any {
	target, key, _ := strings.Cut(path, ".")
	switch dsconfig.TargetLocation(target) {
	case dsconfig.RootTarget:
		return s.root(key)
	case dsconfig.SecureJSONTarget:
		return s.secure(key)
	}
	return s.jsonData[key]
}

// hasValue reports whether a stored value is configured: present and not zero.
func hasValue(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return v != ""
	case bool:
		return v
	case float64:
		return v != 0
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	}
	return true
}
