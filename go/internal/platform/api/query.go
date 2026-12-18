package api

import (
	"net/http"
	"net/url"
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

// checkQuery restores what huma does differently from the contract (a browser and a zod validator):
//   - the query string is read as a browser reads it (URLSearchParams): a bad percent escape stays text, `;` is an
//     ordinary character and `+` is a space, where Go drops the pair or refuses the string;
//   - a query parameter that is present with an empty value is a value, not an absent one, and
//     has to pass its schema (`?limit=` is a 400, `?environment=` fails min length 1);
//   - a scalar parameter given twice is a 400, not the first value;
//   - a boolean is `true`, `false`, `on` or `off` in any case (what oRPC coerces), nothing else:
//     not `1`, not `t`.
//
// A boolean that is accepted is rewritten to `true` or `false` for huma.
func (oc *opContext) checkQuery(r *http.Request) []error {
	query := normalizeQuery(r)
	var errs []error
	rewritten := false
	for _, p := range oc.queryParams {
		values, present := query[p.name]
		if !present || p.schema.Type == huma.TypeArray {
			continue
		}
		loc := "query." + p.name
		switch {
		case len(values) > 1:
			errs = append(errs, detail(loc, "Invalid input: expected "+jsonType(p.schema)+", received array", values))
		case p.schema.Type == huma.TypeBoolean:
			if b, ok := coerceBool(values[0]); ok {
				query.Set(p.name, b)
				rewritten = true
			} else {
				errs = append(errs, detail(loc, "Invalid input: expected boolean, received string", values[0]))
			}
		case values[0] == "":
			errs = append(errs, oc.emptyValue(p)...)
		}
	}
	if rewritten && len(errs) == 0 {
		r.URL.RawQuery = query.Encode()
	}
	return errs
}

// coerceBool is the string-to-boolean rule of oRPC's query coercion.
func coerceBool(v string) (string, bool) {
	switch strings.ToLower(v) {
	case "true", "on":
		return "true", true
	case "false", "off":
		return "false", true
	}
	return "", false
}

// jsonType is the zod name of a schema's type: integers are numbers.
func jsonType(s *huma.Schema) string {
	if s.Type == huma.TypeInteger {
		return huma.TypeNumber
	}
	return s.Type
}

// emptyValue validates an empty value against the schema of the parameter.
func (oc *opContext) emptyValue(p queryParam) []error {
	loc := "query." + p.name
	if p.schema.Type != huma.TypeString {
		return []error{detail(loc, "Invalid input: expected "+jsonType(p.schema)+", received string", "")}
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
