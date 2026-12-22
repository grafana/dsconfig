package httpconfig

import (
	"cmp"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/grafana/dsconfig/dsconfig"
	"golang.org/x/net/http/httpguts"
)

const indexPlaceholder = "{index}"

// Headers that change where or how a request is carried, rather than describing
// it, so a custom header cannot set them. The names are in canonical form.
var reservedHeaders = []string{
	"Connection", "Content-Length", "Host", "Keep-Alive", "Proxy-Authorization",
	"Proxy-Connection", "Te", "Trailer", "Transfer-Encoding", "Upgrade",
}

// The keys the SDK stores custom headers under, and the first index it reads.
const (
	sdkHeaderName       = "httpHeaderName" + indexPlaceholder
	sdkHeaderValue      = "httpHeaderValue" + indexPlaceholder
	sdkHeaderStartIndex = 1
)

// headers reads custom headers, names in jsonData and values in secureJsonData:
// first through the storage mapping of the http.header fields, then from any
// pairs under the SDK's keys that those did not cover. The latter can be
// configured on any instance, so they apply whether or not the schema declares
// them.
//
// A custom Authorization header would replace the credentials of method, so it
// is an error unless method is MethodNone.
func (r *resolver) headers(method Method) ([]Header, error) {
	var headers []Header
	for _, f := range r.fields {
		if f.Role != dsconfig.RoleHTTPHeader || f.Storage == nil || f.Storage.Type != dsconfig.IndexedPairMapping {
			continue
		}
		key, value := f.Storage.Key, f.Storage.Value
		if key.Target != dsconfig.JSONDataTarget || value.Target != dsconfig.SecureJSONTarget ||
			!strings.Contains(key.Pattern, indexPlaceholder) || !strings.Contains(value.Pattern, indexPlaceholder) {
			return nil, configErrorf(f.ID, "unsupported header storage mapping")
		}
		start := 0
		if f.Storage.StartIndex != nil {
			start = *f.Storage.StartIndex
		}
		pairs, err := r.headerPairs(key.Pattern, value.Pattern, start, method)
		if err != nil {
			return nil, err
		}
		headers = append(headers, pairs...)
	}
	pairs, err := r.headerPairs(sdkHeaderName, sdkHeaderValue, sdkHeaderStartIndex, method)
	if err != nil {
		return nil, err
	}
	return append(headers, pairs...), nil
}

// indexedPattern matches the keys of a storage pattern, capturing the index.
func indexedPattern(pattern string) *regexp.Regexp {
	prefix, suffix, _ := strings.Cut(pattern, indexPlaceholder)
	return regexp.MustCompile("^" + regexp.QuoteMeta(prefix) + `(\d+)` + regexp.QuoteMeta(suffix) + "$")
}

// headerPairs returns every stored pair not read yet, in index order, including
// those after a gap in the numbering.
func (r *resolver) headerPairs(keyPattern, valuePattern string, start int, method Method) ([]Header, error) {
	match := indexedPattern(keyPattern)

	type found struct {
		index       int
		key, digits string
	}
	var keys []found
	for key := range r.jsonData {
		if m := match.FindStringSubmatch(key); m != nil && !r.handled["jsonData."+key] {
			if index, err := strconv.Atoi(m[1]); err == nil && index >= start {
				keys = append(keys, found{index, key, m[1]})
			}
		}
	}
	slices.SortFunc(keys, func(a, b found) int {
		return cmp.Or(cmp.Compare(a.index, b.index), cmp.Compare(a.key, b.key))
	})

	var headers []Header
	for _, k := range keys {
		path := "jsonData." + k.key
		name, ok := r.jsonData[k.key].(string)
		if !ok {
			return nil, configErrorf(path, "must be a %s", jsonString)
		}
		valueKey := strings.Replace(valuePattern, indexPlaceholder, k.digits, 1)
		value := r.secure(valueKey)
		r.handled[path], r.handled["secureJsonData."+valueKey] = true, true
		if name == "" && value == "" {
			continue
		}
		if !httpguts.ValidHeaderFieldName(name) || value == "" || !httpguts.ValidHeaderFieldValue(value) {
			return nil, configErrorf(path, "needs a valid header name and value")
		}
		if err := checkHeaderName(path, name, method); err != nil {
			return nil, err
		}
		headers = append(headers, Header{Name: name, Value: newSecret(value)})
	}
	return headers, nil
}

// checkHeaderName refuses a custom header that a client must not take from
// settings. The error quotes the name only in a form listed here.
func checkHeaderName(path, name string, method Method) error {
	switch canonical := http.CanonicalHeaderKey(name); {
	case slices.Contains(reservedHeaders, canonical):
		return configErrorf(path, "the %s header cannot be set", canonical)
	case method != MethodNone && canonical == "Authorization":
		return configErrorf(path, "cannot set Authorization while %s auth is in use", method)
	}
	return nil
}
