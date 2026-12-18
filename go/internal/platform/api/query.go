package api

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	whatwg "github.com/nationallibraryofnorway/whatwg-url/url"
)

// queryParam is a query parameter of an operation, as the document describes it.
type queryParam struct {
	name   string
	schema *huma.Schema
}

func queryParamsOf(doc *huma.Operation) []queryParam {
	var out []queryParam
	for _, p := range doc.Parameters {
		if p.In == "query" && p.Schema != nil {
			out = append(out, queryParam{p.Name, p.Schema})
		}
	}
	return out
}

// checkQuery normalizes and checks the query string before huma reads it:
//   - the query string is read as a browser reads it (URLSearchParams): a bad percent escape stays text, `;` is an
//     ordinary character and `+` is a space, where Go drops the pair or refuses the string (the SPA and the SDKs
//     build their URLs with URLSearchParams);
//   - a query parameter that is present with an empty value is a value, not an absent one, and
//     has to pass its schema (`?limit=` is a 400, `?environment=` fails min length 1);
//   - a scalar parameter given twice is a 400, not the first value.
//
// Booleans are left to huma: `true` and `false` (and `1` and `0`).
func (oc *opContext) checkQuery(r *http.Request) []error {
	query := normalizeQuery(r)
	var errs []error
	for _, p := range oc.queryParams {
		values, present := query[p.name]
		if !present || p.schema.Type == huma.TypeArray {
			continue
		}
		loc := "query." + p.name
		switch {
		case len(values) > 1:
			errs = append(errs, detail(loc, "expected a single "+p.schema.Type+" value, got "+strconv.Itoa(len(values)), values))
		case values[0] == "":
			errs = append(errs, oc.emptyValue(p)...)
		}
	}
	return errs
}

// emptyValue validates an empty value against the schema of the parameter.
func (oc *opContext) emptyValue(p queryParam) []error {
	loc := "query." + p.name
	if p.schema.Type != huma.TypeString {
		return []error{detail(loc, "expected "+p.schema.Type+", got an empty value", "")}
	}
	res := &huma.ValidateResult{}
	huma.Validate(oc.api.reg, p.schema, huma.NewPathBuffer([]byte(loc), len(loc)), huma.ModeWriteToServer, "", res)
	return res.Errors
}

// normalizeQuery reads the query string with the WHATWG URLSearchParams rules, and leaves the request with the
// canonical form of it, so that everything after (huma included) sees the parameters a browser
// would: Go's own parser drops a pair with a bad escape and refuses a `;`.
func normalizeQuery(r *http.Request) url.Values {
	values := url.Values{}
	parsed, err := whatwg.Parse("http://h/?" + strings.ReplaceAll(r.URL.RawQuery, "#", "%23"))
	if err != nil {
		return values
	}
	parsed.SearchParams().Iterate(func(p *whatwg.NameValuePair) {
		values.Add(p.Name, p.Value)
	})
	r.URL.RawQuery = values.Encode()
	return values
}
