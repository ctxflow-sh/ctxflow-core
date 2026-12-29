package api

import "github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"

// bearerScheme is the name of the security scheme of the public document.
const bearerScheme = "bearer"

// secure declares how the public document is authenticated: a bearer credential for every operation that has a guard.
// The complete document declares nothing, because the web app uses a cookie.
func secure(root map[string]any) {
	comps, _ := root["components"].(map[string]any)
	if comps == nil {
		comps = map[string]any{}
		root["components"] = comps
	}
	comps["securitySchemes"] = map[string]any{bearerScheme: map[string]any{
		"type": "http", "scheme": bearerScheme,
		"description": "A service key, a personal token or the access token of a `ctxflow login` session. " +
			"An ingest key is not accepted.",
	}}
	paths, _ := root["paths"].(map[string]any)
	for _, item := range paths {
		ops, _ := item.(map[string]any)
		for _, o := range ops {
			op, _ := o.(map[string]any)
			requirements := []any{}
			if op["x-guard"] != string(guard.KindNone) {
				requirements = append(requirements, map[string]any{bearerScheme: []any{}})
			}
			op["security"] = requirements
		}
	}
}
