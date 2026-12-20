package harness

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"sync"
	"testing"
	"time"
)

// VerificationNote is the note of a running verification (LedgerVerificationNoteBody).
type VerificationNote struct {
	LastSeq int `json:"lastSeq"`
}

// VerificationResult is what a verification that ended found (LedgerVerificationResultBody).
type VerificationResult struct {
	OK          bool         `json:"ok"`
	Checked     int          `json:"checked"`
	UpTo        int          `json:"upTo"`
	Floor       *int         `json:"floor"`
	FloorRaised bool         `json:"floorRaised"`
	Error       *VerifyError `json:"error"`
}

// Verification is one verification of a ledger chain (LedgerVerificationBody).
type Verification struct {
	ID          string              `json:"id"`
	Status      string              `json:"status"`
	Paused      bool                `json:"paused"`
	Phase       *string             `json:"phase"`
	PhaseIndex  int                 `json:"phaseIndex"`
	PhaseCount  int                 `json:"phaseCount"`
	Done        int                 `json:"done"`
	Total       *int                `json:"total"`
	Note        *VerificationNote   `json:"note"`
	Result      *VerificationResult `json:"result"`
	Error       *string             `json:"error"`
	RequestedAt time.Time           `json:"requestedAt"`
	StartedAt   *time.Time          `json:"startedAt"`
	HeartbeatAt *time.Time          `json:"heartbeatAt"`
	FinishedAt  *time.Time          `json:"finishedAt"`
}

// Ended reports whether the verification is over: it succeeded (see Result) or failed (see Error).
func (v Verification) Ended() bool { return v.Status == "succeeded" || v.Status == "failed" }

// VerificationLimit is the use of the daily verification limit of the organization (LedgerVerificationLimitBody).
type VerificationLimit struct {
	PerDay    *int      `json:"perDay"`
	UsedToday int       `json:"usedToday"`
	ResetsAt  time.Time `json:"resetsAt"`
}

// VerificationList is the answer of listLedgerVerifications (LedgerVerificationsBody).
type VerificationList struct {
	Verifications []Verification    `json:"verifications"`
	Limit         VerificationLimit `json:"limit"`
}

// VerificationsPath is the path of the verifications of an environment, with the id of one when given.
func VerificationsPath(environmentID string, id ...string) string {
	path := "/api/v1/environments/" + environmentID + "/ledger/verifications"
	if len(id) > 0 {
		path += "/" + id[0]
	}
	return path
}

// StartVerification calls startLedgerVerification as cred.
func StartVerification(t testing.TB, s *Server, cred Credential, environmentID string) Resp {
	t.Helper()
	return API(t, s, cred, http.MethodPost, VerificationsPath(environmentID), nil)
}

// DecodeVerification requires the status, checks the body against go/openapi.json and decodes it with no field the
// type does not name.
func DecodeVerification(t testing.TB, r Resp, status int) Verification {
	t.Helper()
	r.RequireStatus(t, status).ValidateContract(t)
	var v Verification
	dec := json.NewDecoder(bytes.NewReader(r.Body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("%s -> %d: body is not exactly a verification: %v\n%s", r.target, r.Status, err, r.Body)
	}
	return v
}

// GetVerification reads one verification (getLedgerVerification) as cred and requires 200.
func GetVerification(t testing.TB, s *Server, cred Credential, environmentID, id string) Verification {
	t.Helper()
	return DecodeVerification(t, Get(t, s, cred, VerificationsPath(environmentID, id)), http.StatusOK)
}

// ListVerifications reads the latest verifications (listLedgerVerifications) as cred and requires 200.
func ListVerifications(t testing.TB, s *Server, cred Credential, environmentID string, pairs ...string) VerificationList {
	t.Helper()
	query := url.Values{}
	for i := 0; i+1 < len(pairs); i += 2 {
		query.Set(pairs[i], pairs[i+1])
	}
	path := VerificationsPath(environmentID)
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	r := Get(t, s, cred, path).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	var list VerificationList
	dec := json.NewDecoder(bytes.NewReader(r.Body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&list); err != nil {
		t.Fatalf("%s -> %d: body is not exactly a verification list: %v\n%s", path, r.Status, err, r.Body)
	}
	return list
}

// WaitVerification polls the verification every 20 ms until it ended (60 s at most) and returns the last state with
// every distinct state it saw on the way, oldest first.
func WaitVerification(t testing.TB, s *Server, cred Credential, environmentID, id string) (Verification, []Verification) {
	t.Helper()
	var seen []Verification
	deadline := time.Now().Add(60 * time.Second)
	for {
		v := GetVerification(t, s, cred, environmentID, id)
		if len(seen) == 0 || seen[len(seen)-1].Status != v.Status || seen[len(seen)-1].Done != v.Done ||
			seen[len(seen)-1].PhaseIndex != v.PhaseIndex {
			seen = append(seen, v)
		}
		if v.Ended() {
			return v, seen
		}
		if time.Now().After(deadline) {
			t.Fatalf("verification %s did not end in 60 s: %+v", id, v)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// StartVerificationsConcurrently calls startLedgerVerification n times at the same time as cred and returns the answers.
// A transport error fails the test after every request has ended.
func StartVerificationsConcurrently(t testing.TB, s *Server, cred Credential, environmentID string, n int) []Resp {
	t.Helper()
	h := http.Header{}
	if cred.Cookie != "" {
		h.Set("Cookie", cred.Cookie)
		h.Set("Origin", s.BaseURL)
	} else {
		h.Set("Authorization", "Bearer "+cred.Bearer)
	}
	answers := make([]Resp, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			answers[i], errs[i] = send(http.DefaultClient, http.MethodPost, s.BaseURL+VerificationsPath(environmentID), h, nil)
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("start verification (request %d): %v", i, err)
		}
	}
	return answers
}
