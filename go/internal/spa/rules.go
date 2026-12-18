package spa

import (
	"regexp"
	"strings"
)

const docsOrigin = "https://docs.ctxflow.sh"

// docsHome is where every legacy /docs path without its own target goes.
const docsHome = docsOrigin + "/"

// legacyDocs maps the guides the app used to serve to the docs site (shared/docs.ts LEGACY_DOCS_REDIRECTS).
var legacyDocs = map[string]string{
	"/docs":            docsHome,
	"/docs/onboarding": docsOrigin + "/getting-started/quickstart/",
	"/docs/quickstart": docsOrigin + "/instrument/python-sdk/",
}

// legacySegments maps the environment views renamed in the UX pass (shared/legacy-routes.ts).
var legacySegments = map[string]string{
	"actions": "tools",
	"catalog": "documents",
	"signals": "data-received",
}

var (
	// retiredRoutes are the endpoints of the retired edge worker.
	retiredRoutes = []*regexp.Regexp{
		regexp.MustCompile(`^/v1/adapters(?:/|$)`),
		regexp.MustCompile(`^/api/adapters(?:/|$)`),
		regexp.MustCompile(`^/api/environments/[^/]+/adapters(?:/|$)`),
		regexp.MustCompile(`^/api/projects/[^/]+/environments/[^/]+/adapters(?:/|$)`),
	}
	// serverDocuments are the routes of the OAuth metadata documents and everything below them: when the server
	// has no such document (OAuth off, an unknown suffix) the answer is a 404, never the app shell.
	serverDocuments = regexp.MustCompile(`^/\.well-known/oauth-(?:authorization-server|protected-resource)(?:/|$)`)
	// traceIDView is a bare 32-hex OpenTelemetry trace id where a turn ref goes (what an engineer copies from a trace viewer).
	traceIDView = regexp.MustCompile(`^/projects/([^/]+)/environments/([^/]+)/turns/([0-9a-fA-F]{32})(/.*)?$`)
	legacyView  = regexp.MustCompile(`^(/projects/[^/]+/environments/[^/]+)/([^/]+)(/.*)?$`)
)

// retiredMessage is the body of the 410 of a retired route.
const retiredMessage = "The edge worker and its adapters are retired; see " + docsHome

// isRetired reports whether path is an endpoint of the retired edge worker.
func isRetired(path string) bool {
	for _, re := range retiredRoutes {
		if re.MatchString(path) {
			return true
		}
	}
	return false
}

// isAPIPath reports whether path is under /api (the per-tenant, never cached responses).
func isAPIPath(path string) bool { return path == "/api" || strings.HasPrefix(path, "/api/") }

// legacyDocsTarget is the docs-site URL of a /docs path; "" when path is not one.
func legacyDocsTarget(path string) string {
	if path != "/docs" && !strings.HasPrefix(path, "/docs/") {
		return ""
	}
	if target, ok := legacyDocs[strings.TrimSuffix(path, "/")]; ok {
		return target
	}
	return legacyDocs["/docs"]
}

// legacyViewTarget is the new URL of an environment view that was renamed; "" when path is not one. path is the
// escaped path and rawQuery the query string, which is kept.
func legacyViewTarget(path, rawQuery string) string {
	m := legacyView.FindStringSubmatch(path)
	if m == nil {
		return ""
	}
	renamed, ok := legacySegments[m[2]]
	if !ok {
		return ""
	}
	target := m[1] + "/" + renamed + m[3]
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	return target
}

// acceptsHTML reports whether a request with this Accept header may get the app shell: a browser navigation, or a
// client with no preference (a wildcard, or no header: curl, uptime monitors).
func acceptsHTML(accept string, present bool) bool {
	return !present || strings.Contains(accept, "text/html") || strings.Contains(accept, "*/*")
}
