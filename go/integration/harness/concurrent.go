package harness

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"
)

// APIConcurrently sends one request per body to the same route at the same time as cred and returns the answers in the
// order of the bodies; a nil body sends none. A transport error fails the test after every request has ended.
func APIConcurrently(t testing.TB, s *Server, cred Credential, method, path string, bodies []any) []Resp {
	t.Helper()
	base := http.Header{}
	if cred.Cookie != "" {
		base.Set("Cookie", cred.Cookie)
		base.Set("Origin", s.BaseURL)
	} else {
		base.Set("Authorization", "Bearer "+cred.Bearer)
	}
	answers := make([]Resp, len(bodies))
	errs := make([]error, len(bodies))
	var wg sync.WaitGroup
	for i, body := range bodies {
		wg.Go(func() {
			h := base.Clone()
			var data []byte
			if body != nil {
				if data, errs[i] = json.Marshal(body); errs[i] != nil {
					return
				}
				h.Set("Content-Type", "application/json")
			}
			answers[i], errs[i] = send(http.DefaultClient, method, s.BaseURL+path, h, data)
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("%s %s (request %d): %v", method, path, i, err)
		}
	}
	return answers
}
