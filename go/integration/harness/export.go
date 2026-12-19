package harness

import (
	"net/http"
	"strings"
	"testing"
)

// ExportLine is a line of the NDJSON export of a project (GET /api/v1/projects/{id}/export), with the fields of every
// type that a test reads: the type (manifest, event, text, end) and, for the event and text lines, the trace id.
type ExportLine struct {
	Type    string  `json:"type"`
	TraceID *string `json:"trace_id"`
}

// ExportLines downloads the export of a project as cred and decodes its lines.
func ExportLines(t testing.TB, s *Server, cred Credential, projectID string) []ExportLine {
	t.Helper()
	r := Get(t, s, cred, "/api/v1/projects/"+projectID+"/export").RequireStatus(t, http.StatusOK)
	var lines []ExportLine
	for _, text := range strings.Split(string(r.Body), "\n") {
		if text == "" {
			continue
		}
		var l ExportLine
		DecodeJSON(t, text, &l)
		lines = append(lines, l)
	}
	return lines
}
