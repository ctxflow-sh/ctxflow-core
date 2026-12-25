package ingest

import (
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

type scoresBody struct {
	Accepted int          `json:"accepted"`
	Errors   []scoreError `json:"errors"`
}

// scores answers POST /v1/scores: the key, the body limits, the encodings and the error shape of /v1/traces, with a
// JSON body.
func (h *Handler) scores(w http.ResponseWriter, r *http.Request) {
	if err := h.acceptScores(w, r); err != nil {
		h.unavailable(w, "/v1/scores", FormatJSON, err)
	}
}

// acceptScores answers the request; a returned error is an unexpected failure.
func (h *Handler) acceptScores(w http.ResponseWriter, r *http.Request) error {
	key, err := h.authenticate(w, r, "/v1/scores", FormatJSON)
	if key == nil {
		return err
	}
	if format, known := wireFormat(r); !known || format != FormatJSON {
		fail(w, FormatJSON, http.StatusUnsupportedMediaType, wire.RPCInvalidArgument, "Content-Type must be application/json")
		return nil
	}
	gzipped, ok := contentEncoding(w, r, FormatJSON)
	if !ok {
		return nil
	}
	request, done, err := h.readScores(w, r, gzipped)
	if done || err != nil {
		return err
	}
	refused, err := h.svc.writeScores(r.Context(), chainOf(*key), request)
	if err != nil {
		return err
	}
	h.touch(r.Context(), "/v1/scores", *key)
	out := scoresBody{Accepted: request.total - len(refused), Errors: refused}
	if out.Errors == nil {
		out.Errors = []scoreError{}
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// readScores reads and decodes the body. done is true when it already answered with a client error.
func (h *Handler) readScores(w http.ResponseWriter, r *http.Request, gzipped bool) (request scoreRequest, done bool, err error) {
	body, err := h.readBody(w, r, gzipped)
	if err == nil && body == nil {
		fail(w, FormatJSON, http.StatusRequestEntityTooLarge, wire.RPCInvalidArgument, "request body too large")
		return request, true, nil
	}
	if err == nil {
		request, err = decodeScoreRequest(body)
	}
	if err != nil {
		done, err = h.clientError(w, FormatJSON, err)
	}
	return request, done, err
}
