package httpconfig

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/grafana/dsconfig/dsconfig"
	"golang.org/x/net/http/httpguts"
)

const indexPlaceholder = "{index}"

// headers reads custom headers through the storage mapping of the http.header
// fields: names in jsonData, values in secureJsonData.
func (r *resolver) headers() ([]Header, error) {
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
		pairs, err := r.headerPairs(key.Pattern, value.Pattern, start)
		if err != nil {
			return nil, err
		}
		headers = append(headers, pairs...)
	}
	return headers, nil
}

// indexedPattern matches the keys of a storage pattern, capturing the index.
func indexedPattern(pattern string) *regexp.Regexp {
	prefix, suffix, _ := strings.Cut(pattern, indexPlaceholder)
	return regexp.MustCompile("^" + regexp.QuoteMeta(prefix) + `(\d+)` + regexp.QuoteMeta(suffix) + "$")
}

// headerPairs returns every stored pair in index order, including those after a
// gap in the numbering.
func (r *resolver) headerPairs(keyPattern, valuePattern string, start int) ([]Header, error) {
	match := indexedPattern(keyPattern)

	type found struct {
		index       int
		key, digits string
	}
	var keys []found
	for key := range r.jsonData {
		if m := match.FindStringSubmatch(key); m != nil {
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
		value := r.secure(strings.Replace(valuePattern, indexPlaceholder, k.digits, 1))
		r.handled[path] = true
		if name == "" && value == "" {
			continue
		}
		if !httpguts.ValidHeaderFieldName(name) || value == "" || !httpguts.ValidHeaderFieldValue(value) {
			return nil, configErrorf(path, "needs a valid header name and value")
		}
		headers = append(headers, Header{Name: name, Value: newSecret(value)})
	}
	return headers, nil
}
