package licensestub

import (
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
)

const versionCheckPath = "/v1/version-check"

// pingIDPattern is the shape of a ping_id on the wire.
var pingIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{22,64}$`)

// versionAnswer is what the stub answers to a well-formed version check.
type versionAnswer struct {
	status int
	// body is the JSON document of the answer; raw, when not empty, is sent in its place as it is.
	body any
	raw  string
	// retryAfter is the value of the Retry-After header in seconds; 0 sends none.
	retryAfter int64
}

// defaultVersionAnswer knows no release and no advisory.
func defaultVersionAnswer() versionAnswer {
	return versionAnswer{status: http.StatusOK, body: map[string]any{
		"latest": nil, "outdated": nil, "supported": nil, "min_supported": nil, "advisories": []any{},
	}}
}

// versionCheck answers POST /v1/version-check; a malformed body is a 400, as the contract says.
func (s *Stub) versionCheck(w http.ResponseWriter, b map[string]any) {
	id, hasID := requiredString(b, "ping_id")
	version, hasVersion := requiredString(b, "version")
	if !hasID || !pingIDPattern.MatchString(id) || !hasVersion || len(version) > 64 {
		reply(w, http.StatusBadRequest, map[string]any{"error": "bad_request"})
		return
	}
	a := s.versionAnswer
	w.Header().Set("Cache-Control", "no-store")
	if a.retryAfter > 0 {
		w.Header().Set("Retry-After", strconv.FormatInt(a.retryAfter, 10))
	}
	if a.raw == "" {
		reply(w, a.status, a.body)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(a.status)
	if _, err := io.WriteString(w, a.raw); err != nil {
		log.Printf("license stub: write the reply: %v", err)
	}
}

// setVersionCheck is POST /control/version-check: the answer of every later version check. Every field is optional:
// status (default 200), body (the JSON document), raw (a body sent as it is, for one that is not valid) and
// retry_after (seconds). An empty request restores the default answer.
func (s *Stub) setVersionCheck(b map[string]any) answer {
	a := defaultVersionAnswer()
	status, hasStatus, validStatus := positiveInt(b, "status")
	retryAfter, _, validRetry := positiveInt(b, "retry_after")
	raw, validRaw := optionalString(b, "raw")
	if !validStatus || !validRetry || !validRaw || (hasStatus && (status < 200 || status > 599)) {
		return badRequest
	}
	if hasStatus {
		a.status = int(status)
	}
	if body, has := b["body"]; has {
		a.body = body
	}
	a.raw, a.retryAfter = raw, retryAfter
	s.versionAnswer = a
	return ok(nil)
}
