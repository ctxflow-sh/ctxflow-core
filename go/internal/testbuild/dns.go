//go:build testbuild

package testbuild

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sync"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
)

// txtRecords are the DNS TXT records of the test build, in memory: a name that was not set has none.
type txtRecords struct {
	mu     sync.Mutex
	byName map[string][]string
}

// LookupTXT returns the records set for name.
func (r *txtRecords) LookupTXT(_ context.Context, name string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.byName[name]), nil
}

func (r *txtRecords) set(name string, values []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.byName[name] = slices.Clone(values)
}

// TXTSeam replaces the system resolver with records that the test sets; no DNS query leaves the server.
func TXTSeam(TXTResolver) (TXTResolver, func(name string, values []string)) {
	records := &txtRecords{byName: map[string][]string{}}
	return records, records.set
}

// registerTXTRoute lets a test publish the TXT records of a name.
func registerTXTRoute(a *api.API, set func(name string, values []string)) {
	api.Raw(a, http.MethodPost, "/api/_test/dns/txt", guard.None(),
		func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) {
			var body struct {
				Name   string   `json:"name"`
				Values []string `json:"values"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil || body.Name == "" {
				writeJSON(w, http.StatusBadRequest, `{"message":"invalid body"}`)
				return
			}
			set(body.Name, body.Values)
			writeOK(w)
		})
}
