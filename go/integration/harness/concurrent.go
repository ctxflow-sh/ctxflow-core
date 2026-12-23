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
	creds := make([]Credential, len(bodies))
	for i := range creds {
		creds[i] = cred
	}
	return concurrently(t, s, creds, method, path, bodies)
}

// APIAsEach sends the same request with no body once per credential, all at the same time, and returns the answers in
// the order of the credentials.
func APIAsEach(t testing.TB, s *Server, creds []Credential, method, path string) []Resp {
	t.Helper()
	return concurrently(t, s, creds, method, path, make([]any, len(creds)))
}

// concurrently sends the request i with creds[i] and bodies[i], all at the same time.
func concurrently(t testing.TB, s *Server, creds []Credential, method, path string, bodies []any) []Resp {
	t.Helper()
	answers := make([]Resp, len(bodies))
	errs := make([]error, len(bodies))
	var wg sync.WaitGroup
	for i, body := range bodies {
		wg.Go(func() {
			h := http.Header{}
			if creds[i].Cookie != "" {
				h.Set("Cookie", creds[i].Cookie)
				h.Set("Origin", s.BaseURL)
			} else {
				h.Set("Authorization", "Bearer "+creds[i].Bearer)
			}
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
