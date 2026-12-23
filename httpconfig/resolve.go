package httpconfig

import (
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/dsconfig/dsconfig"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"golang.org/x/net/http/httpguts"
)

// Storage paths the SDK applies from its own fixed key names.
const (
	pathTLSAuth       = "jsonData.tlsAuth"
	pathTLSWithCA     = "jsonData.tlsAuthWithCACert"
	pathServerName    = "jsonData.serverName"
	pathCACert        = "secureJsonData.tlsCACert"
	pathClientCert    = "secureJsonData.tlsClientCert"
	pathClientKey     = "secureJsonData.tlsClientKey"
	pathProxyPassword = "secureJsonData.secureSocksProxyPassword"
)

// sdkPaths are settings that change how a client connects, whether or not a
// schema declares them. Each must be applied or switched off.
var sdkPaths = []string{
	"root.url", "root.basicAuth", "root.user",
	"jsonData.basicAuth", "jsonData.oauthPassThru", "jsonData.sigV4Auth",
	"jsonData.tlsSkipVerify", pathTLSAuth, pathTLSWithCA,
	"jsonData.timeout", "jsonData.keepCookies",
}

// Roles under these prefixes describe the connection.
var connectionRoles = []string{"auth.", "tls.", "transport.", "endpoint.", "http."}

// resolver tracks which stored settings have been accounted for, so that none
// is dropped silently.
type resolver struct {
	settings
	fields []dsconfig.ConfigField // storage fields
	all    []dsconfig.ConfigField
	// handled holds storage paths that are applied, or switched off by their flag.
	handled map[string]bool
}

// Resolve reads the connection settings of an instance through the roles in its
// schema. It does no I/O. The schema must have its baseFields resolved, as
// dsconfig.ParseAndResolveSchemaJSON does.
//
// A configured connection setting that cannot be applied is a *ConfigError.
func Resolve(schema *dsconfig.Schema, in backend.DataSourceInstanceSettings) (Spec, error) {
	if schema == nil || len(schema.BaseFields) > 0 {
		return Spec{}, configErrorf("schema", "must be non-nil with baseFields resolved")
	}
	s, err := readSettings(in)
	if err != nil {
		return Spec{}, err
	}
	r := &resolver{settings: s, all: schema.Fields, handled: map[string]bool{pathProxyPassword: true}}
	for _, f := range schema.Fields {
		if f.Kind != dsconfig.VirtualField && f.Target != nil {
			r.fields = append(r.fields, f)
		}
	}

	var spec Spec
	if spec.BaseURL, err = r.baseURL(); err != nil {
		return Spec{}, err
	}
	if spec.Auth, err = r.auth(); err != nil {
		return Spec{}, err
	}
	if spec.TLS, err = r.tls(); err != nil {
		return Spec{}, err
	}
	if spec.RequestTimeout, err = r.timeout(); err != nil {
		return Spec{}, err
	}
	if spec.Headers, err = r.headers(spec.Auth.Method); err != nil {
		return Spec{}, err
	}
	if err := r.checkUnapplied(); err != nil {
		return Spec{}, err
	}
	return spec, nil
}

// take returns the value of the one field with the role that has a value, or
// nil, and marks every field with the role as handled. The path names the field,
// or the role when no field has a value.
func (r *resolver) take(role dsconfig.Role) (string, any, error) {
	path, value := string(role), any(nil)
	for _, f := range r.fields {
		if f.Role != role {
			continue
		}
		r.handled[f.Path()] = true
		v := r.lookup(f)
		if !hasValue(v) {
			continue
		}
		if value != nil && f.Path() != path {
			return "", nil, configErrorf(f.Path(), "%s also has a value for role %s", path, role)
		}
		path, value = f.Path(), v
	}
	return path, value, nil
}

func takeAs[T any](r *resolver, role dsconfig.Role, jsonType string) (T, error) {
	var zero T
	path, value, err := r.take(role)
	if err != nil || value == nil {
		return zero, err
	}
	typed, ok := value.(T)
	if !ok {
		return zero, configErrorf(path, "must be a %s", jsonType)
	}
	return typed, nil
}

func (r *resolver) str(role dsconfig.Role) (string, error) {
	return takeAs[string](r, role, jsonString)
}

func (r *resolver) flag(role dsconfig.Role) (bool, error) {
	return takeAs[bool](r, role, jsonBool)
}

// declares reports whether the schema has a storage field at path, with the role
// if one is given.
func (r *resolver) declares(path string, role dsconfig.Role) bool {
	return slices.ContainsFunc(r.fields, func(f dsconfig.ConfigField) bool {
		return f.Path() == path && (role == "" || f.Role == role)
	})
}

func (r *resolver) baseURL() (*url.URL, error) {
	path, value, err := r.take(dsconfig.RoleEndpointBaseURL)
	if err != nil {
		return nil, err
	}
	if value == nil {
		value = r.defaultOf(dsconfig.RoleEndpointBaseURL)
	}
	raw, ok := value.(string)
	if !ok {
		return nil, configErrorf(path, "a base URL is required")
	}
	// url.Parse errors quote the input, so they are not passed on.
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, configErrorf(path, "must be an absolute http or https URL")
	}
	if u.User != nil {
		return nil, configErrorf(path, "must not contain credentials")
	}
	return u, nil
}

// defaultOf returns the schema default of the first field with the role.
func (r *resolver) defaultOf(role dsconfig.Role) any {
	for _, f := range r.fields {
		if f.Role == role && f.DefaultValue != nil {
			return f.DefaultValue
		}
	}
	return nil
}

func (r *resolver) auth() (Auth, error) {
	none := Auth{Method: MethodNone}
	if err := r.checkAuthSelection(); err != nil {
		return none, err
	}
	method, err := r.method()
	if err != nil {
		return none, err
	}
	switch method {
	case MethodBasic:
		return r.basic()
	case MethodBearer:
		return r.bearer()
	}
	// Credentials stored for basic auth are switched off by its flag.
	if r.hasRole(dsconfig.RoleAuthBasicEnabled) {
		r.switchOff(dsconfig.RoleAuthBasicUsername, dsconfig.RoleAuthBasicPassword)
	}
	return none, nil
}

// method picks the auth method. The *.enabled flags decide when the schema has
// any. Otherwise the schema must declare one method or none, and no selector.
func (r *resolver) method() (Method, error) {
	if slices.ContainsFunc(r.fields, func(f dsconfig.ConfigField) bool { return isAuthFlag(f.Role) }) {
		on, err := r.flag(dsconfig.RoleAuthBasicEnabled)
		if on {
			return MethodBasic, err
		}
		return MethodNone, err
	}
	declared := map[string]bool{}
	for _, f := range r.all {
		if name, ok := strings.CutPrefix(string(f.Role), "auth."); ok {
			name, _, _ = strings.Cut(name, ".")
			declared[name] = true
		}
	}
	switch {
	case len(declared) == 0:
		return MethodNone, nil
	case len(declared) == 1 && declared["basic"]:
		return MethodBasic, nil
	case len(declared) == 1 && declared["bearer"]:
		return MethodBearer, nil
	}
	return MethodNone, configErrorf("schema", "cannot tell which auth method is selected")
}

func (r *resolver) basic() (Auth, error) {
	username, err := r.str(dsconfig.RoleAuthBasicUsername)
	if err != nil {
		return Auth{}, err
	}
	password, err := r.str(dsconfig.RoleAuthBasicPassword)
	if err != nil {
		return Auth{}, err
	}
	if username == "" || password == "" {
		return Auth{}, configErrorf("auth.basic", "username and password are both required")
	}
	r.handled["root.user"] = true // the schema's username replaces it
	return Auth{Method: MethodBasic, Username: username, Password: newSecret(password)}, nil
}

func (r *resolver) bearer() (Auth, error) {
	path, value, err := r.take(dsconfig.RoleAuthBearerToken)
	if err != nil {
		return Auth{}, err
	}
	token, ok := value.(string)
	if !ok || !httpguts.ValidHeaderFieldValue(token) {
		return Auth{}, configErrorf(path, "a valid bearer token is required")
	}
	return Auth{Method: MethodBearer, Token: newSecret(token)}, nil
}

// switchOff marks the fields with these roles as not in use.
func (r *resolver) switchOff(roles ...dsconfig.Role) {
	for _, f := range r.fields {
		if slices.Contains(roles, f.Role) {
			r.handled[f.Path()] = true
		}
	}
}

func (r *resolver) hasRole(role dsconfig.Role) bool {
	return slices.ContainsFunc(r.fields, func(f dsconfig.ConfigField) bool { return f.Role == role })
}

// checkAuthSelection fails on any sign of a method other than none or basic, so
// that such an instance is never sent unauthenticated.
func (r *resolver) checkAuthSelection() error {
	roles := make(map[string]dsconfig.Role, len(r.all))
	for _, f := range r.all {
		roles[f.ID] = f.Role
	}
	for _, f := range r.all {
		if f.Kind != dsconfig.VirtualField || f.Role != dsconfig.RoleAuthDiscriminator {
			continue
		}
		// The selector is not evaluated, so the flags it writes have to say
		// everything it can select.
		unknown := len(f.Effects) == 0
		for _, effect := range f.Effects {
			for id := range effect.Set {
				unknown = unknown || !isAuthFlag(roles[id])
			}
		}
		if unknown {
			return configErrorf(f.ID, "cannot tell which auth method is selected")
		}
	}
	for _, f := range r.fields {
		switch {
		case !hasValue(r.lookup(f)):
		case f.Role == dsconfig.RoleAuthDiscriminator:
			return configErrorf(f.Path(), "a stored auth method selector is not supported")
		case isAuthFlag(f.Role) && f.Role != dsconfig.RoleAuthBasicEnabled:
			return configErrorf(f.Path(), "this auth method is not supported")
		}
	}
	return nil
}

func isAuthFlag(role dsconfig.Role) bool {
	return strings.HasPrefix(string(role), "auth.") && strings.HasSuffix(string(role), ".enabled")
}

// tls accounts for the TLS settings the SDK applies, and requires the material
// that an enabled flag promises.
func (r *resolver) tls() (TLS, error) {
	skip, err := r.flag(dsconfig.RoleTransportTLSSkipVerify)
	if err != nil {
		return TLS{}, err
	}
	type material struct {
		path string
		role dsconfig.Role
	}
	for _, gate := range []struct {
		flag     string
		material []material
	}{
		{pathTLSAuth, []material{{pathClientCert, dsconfig.RoleTLSClientCert}, {pathClientKey, dsconfig.RoleTLSClientKey}}},
		{pathTLSWithCA, []material{{pathCACert, dsconfig.RoleTLSCACert}}},
	} {
		if !r.declares(gate.flag, "") {
			continue
		}
		r.handled[gate.flag] = true
		if r.declares(pathServerName, dsconfig.RoleTLSServerName) {
			r.handled[pathServerName] = true
		}
		on := r.at(gate.flag) == true
		for _, m := range gate.material {
			declared := r.declares(m.path, m.role)
			if declared {
				r.handled[m.path] = true
			}
			if on && (!declared || !hasValue(r.at(m.path))) {
				return TLS{}, configErrorf(m.path, "is required when %s is on", gate.flag)
			}
		}
	}
	return TLS{InsecureSkipVerify: skip}, nil
}

// timeout returns the configured request timeout in whole seconds, given as a
// number or a numeric string. Zero means the default.
func (r *resolver) timeout() (time.Duration, error) {
	path, value, err := r.take(dsconfig.RoleTransportTimeoutSeconds)
	if err != nil || value == nil {
		return 0, err
	}
	seconds, ok := value.(float64)
	if text, isString := value.(string); isString {
		seconds, err = strconv.ParseFloat(text, 64)
		ok = err == nil
	}
	if !ok || seconds != math.Trunc(seconds) || seconds < 0 || seconds > math.MaxInt32 {
		return 0, configErrorf(path, "must be a whole number of seconds, zero or more")
	}
	return time.Duration(seconds) * time.Second, nil
}

// checkUnapplied fails if a configured connection setting is not handled.
func (r *resolver) checkUnapplied() error {
	for _, f := range r.fields {
		if !isConnection(f) {
			continue
		}
		if !r.handled[f.Path()] && hasValue(r.lookup(f)) {
			return unapplied(f.Path())
		}
		// Indexed pairs are stored under keys of their own, not at the path.
		for _, path := range r.indexedKeys(f) {
			if !r.handled[path] && hasValue(r.at(path)) {
				return unapplied(path)
			}
		}
	}
	var headerKeys []string
	for key := range r.jsonData {
		if headerNameKey.MatchString(key) {
			headerKeys = append(headerKeys, "jsonData."+key)
		}
	}
	slices.Sort(headerKeys)
	for _, path := range slices.Concat(sdkPaths, headerKeys) {
		if !r.handled[path] && hasValue(r.at(path)) {
			return unapplied(path)
		}
	}
	return nil
}

// isConnection reports whether a field is a connection setting. Every stored
// secret counts, with or without a role.
func isConnection(f dsconfig.ConfigField) bool {
	secretPair := f.Storage != nil && f.Storage.Value != nil && f.Storage.Value.Target == dsconfig.SecureJSONTarget
	return *f.Target == dsconfig.SecureJSONTarget || secretPair ||
		slices.ContainsFunc(connectionRoles, func(prefix string) bool {
			return strings.HasPrefix(string(f.Role), prefix)
		})
}

// indexedKeys returns the stored paths that match the key pattern of an indexed
// pair field, and, except for headers, its value pattern. A header value without
// a name sends nothing and is left over from a removed header.
func (r *resolver) indexedKeys(f dsconfig.ConfigField) []string {
	if f.Storage == nil || f.Storage.Type != dsconfig.IndexedPairMapping {
		return nil
	}
	mappings := []*dsconfig.MappingField{f.Storage.Key}
	if f.Role != dsconfig.RoleHTTPHeader {
		mappings = append(mappings, f.Storage.Value)
	}
	var paths []string
	for _, m := range mappings {
		match := indexedPattern(m.Pattern)
		add := func(key string) {
			if match.MatchString(key) {
				paths = append(paths, string(m.Target)+"."+key)
			}
		}
		if m.Target == dsconfig.SecureJSONTarget {
			for key := range r.in.DecryptedSecureJSONData {
				add(key)
			}
		} else {
			for key := range r.jsonData {
				add(key)
			}
		}
	}
	slices.Sort(paths)
	return paths
}

func unapplied(path string) error {
	return configErrorf(path, "is configured but cannot be applied")
}
