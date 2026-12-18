// Package instance holds what the running deployment says about itself.
package instance

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// SemconvVersion is the version of the ctxflow semantic conventions this build understands.
const SemconvVersion = "0.6.0"

const pingTimeout = 5 * time.Second

// pinger checks that the database answers.
type pinger interface {
	Ping(ctx context.Context) error
}

// Routes registers the instance routes on mux.
func Routes(mux *http.ServeMux, db pinger) {
	mux.HandleFunc("GET /api/v1/health", health(db))
}

type healthBody struct {
	Status  string `json:"status"`
	DB      string `json:"db"`
	Semconv string `json:"semconv"`
}

// errorBody is the error envelope of the API (a defined error of the contract).
type errorBody struct {
	Defined bool       `json:"defined"`
	Code    string     `json:"code"`
	Status  int        `json:"status"`
	Message string     `json:"message"`
	Data    healthBody `json:"data"`
}

// health answers 200 while the database answers and 503 with the degraded
// report when it does not.
func health(db pinger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), pingTimeout)
		defer cancel()
		if err := db.Ping(ctx); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, errorBody{
				Defined: true,
				Code:    "DEGRADED",
				Status:  http.StatusServiceUnavailable,
				Message: "Database unreachable",
				Data:    healthBody{Status: "degraded", DB: "unreachable", Semconv: SemconvVersion},
			})
			return
		}
		writeJSON(w, http.StatusOK, healthBody{Status: "ok", DB: "ok", Semconv: SemconvVersion})
	}
}

// writeJSON writes body as compact JSON with no trailing newline, as the Node server does.
func writeJSON(w http.ResponseWriter, status int, body any) {
	data, err := json.Marshal(body)
	if err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(status)
	_, _ = w.Write(data) // the client is gone when this fails; nothing to do
}
