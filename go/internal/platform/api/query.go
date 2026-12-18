package api

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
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

// checkQuery restores two things huma does differently from the TypeScript core:
//   - a query parameter that is present with an empty value is a value, not an absent one, and
//     has to pass its schema (`?limit=` is a 400, `?environment=` fails min length 1);
//   - a scalar parameter given twice is a 400, not the first value.
//
// It returns the VALIDATION envelope, or nil when the query is fine.
func (a *API) checkQuery(params []queryParam, r *http.Request) *envelope {
	query := r.URL.Query()
	var issues []apierr.ValidationIssue
	for _, p := range params {
		values, present := query[p.name]
		if !present || p.schema.Type == huma.TypeArray {
			continue
		}
		if len(values) > 1 {
			issues = append(issues, apierr.ValidationIssue{Path: []any{p.name}, Message: "expected a single value, received several"})
			continue
		}
		if values[0] == "" {
			issues = append(issues, a.emptyIssues(p)...)
		}
	}
	if len(issues) == 0 {
		return nil
	}
	return newEnvelope(apierr.Validation, true, "", apierr.ValidationData{Issues: issues})
}

// emptyIssues validates an empty value against the schema of the parameter.
func (a *API) emptyIssues(p queryParam) []apierr.ValidationIssue {
	if p.schema.Type != huma.TypeString {
		return []apierr.ValidationIssue{{Path: []any{p.name}, Message: "expected " + p.schema.Type + ", received an empty value"}}
	}
	res := &huma.ValidateResult{}
	location := "query." + p.name
	huma.Validate(a.reg, p.schema, huma.NewPathBuffer([]byte(location), len(location)), huma.ModeWriteToServer, "", res)
	return issuesOf(res.Errors)
}
