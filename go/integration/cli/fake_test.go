//go:build integration

package cli

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// fakeAPI is a local server for the answers a real one does not give on demand. It counts the requests it gets.
type fakeAPI struct {
	url  string
	hits atomic.Int64
}

func startFake(t *testing.T, answer http.HandlerFunc) *fakeAPI {
	t.Helper()
	fake := &fakeAPI{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.hits.Add(1)
		answer(w, r)
	}))
	t.Cleanup(server.Close)
	fake.url = server.URL
	return fake
}

// envelope answers every request with an error envelope of the API.
func envelope(status int, body string, header ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		for i := 0; i+1 < len(header); i += 2 {
			w.Header().Set(header[i], header[i+1])
		}
		w.WriteHeader(status)
		_, err := w.Write([]byte(body))
		if err != nil {
			return
		}
	}
}
