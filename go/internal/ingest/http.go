package ingest

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/apikeys"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/httpserver"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

const (
	// retryAfterSeconds is how long a client waits before it retries after a 503.
	retryAfterSeconds = 5
	// maxGzipRatio is the most a gzip body may inflate to, as a multiple of its size, above ratioFloorBytes. JSON and
	// protobuf spans compress about 5 to 20 times; 100 leaves room for very repetitive batches.
	maxGzipRatio    = 100
	ratioFloorBytes = 256 * 1024
	// backgroundTimeout bounds the best-effort writes that follow a response.
	backgroundTimeout = 10 * time.Second
)

// Handler serves the OTLP/HTTP routes. They are authenticated by project API key, not by the credentials of the
// guards, so they are mounted with guard.None and check the key themselves with OTLP-shaped errors.
type Handler struct {
	svc    *Service
	keys   *apikeys.Service
	limits Limits
	log    *slog.Logger
	// activity is called when a key resolved: the request has reached the database (it starts the due jobs).
	activity func()
}

// NewHandler returns the Handler of the ingest routes.
func NewHandler(svc *Service, keys *apikeys.Service, limits Limits, log *slog.Logger) *Handler {
	return &Handler{svc: svc, keys: keys, limits: limits, log: log}
}

// SetActivity sets what runs when the key of a request resolves; it must return at once.
func (h *Handler) SetActivity(fn func()) { h.activity = fn }

// Register mounts POST /v1/traces, POST /v1/scores and GET /v1/whoami on a.
func (h *Handler) Register(a *api.API) {
	api.Raw(a, http.MethodPost, "/v1/traces", guard.None(), func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) { h.traces(w, r) })
	api.Raw(a, http.MethodPost, "/v1/scores", guard.None(), func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) { h.scores(w, r) })
	api.Raw(a, http.MethodGet, "/v1/whoami", guard.None(), func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) { h.whoami(w, r) })
}

// wireFormat is the format from Content-Type, or false when unsupported.
func wireFormat(r *http.Request) (WireFormat, bool) {
	kind, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "application/x-protobuf":
		return FormatProtobuf, true
	case "application/json":
		return FormatJSON, true
	}
	return "", false
}

// succeed writes the OTLP response of an accepted export, with what was left out of it.
func succeed(w http.ResponseWriter, format WireFormat, leftOut string) {
	// The escape is there for gosec G705, which follows the request into this raw body. The message is fixed text and
	// counts and it must stay without HTML special characters (< > & ' "): the escape would turn them into entities.
	leftOut = html.EscapeString(leftOut)
	if format == FormatProtobuf {
		w.Header().Set("Content-Type", "application/x-protobuf")
		_, _ = w.Write(EncodeTraceResponse(leftOut))
		return
	}
	writeJSON(w, http.StatusOK, traceResponse{PartialSuccess: partialSuccess{ErrorMessage: leftOut}})
}

// fail writes an OTLP error response: google.rpc.Status as protobuf or JSON, matching the request.
func fail(w http.ResponseWriter, format WireFormat, status int, code uint32, message string) {
	if format == FormatProtobuf {
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(status)
		_, _ = w.Write(EncodeRPCStatus(code, message))
		return
	}
	writeJSON(w, status, wire.RPCStatus{Code: code, Message: message})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	data, err := json.Marshal(body)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// unavailable answers anything that is not a client mistake: OTLP exporters retry 503, not 500.
func (h *Handler) unavailable(w http.ResponseWriter, route string, format WireFormat, err error) {
	h.log.Error("ingest: unavailable", "route", route, "error", err)
	w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds))
	fail(w, format, http.StatusServiceUnavailable, wire.RPCUnavailable, "temporarily unavailable, retry later")
}

func (h *Handler) traces(w http.ResponseWriter, r *http.Request) {
	format, known := wireFormat(r)
	answer := format
	if !known {
		answer = FormatJSON
	}
	if err := h.ingest(w, r, format, known); err != nil {
		h.unavailable(w, "/v1/traces", answer, err)
	}
}

// traceResponse is the JSON ExportTraceServiceResponse. No span is ever rejected on its own, so rejectedSpans stays at
// its default, 0, which the JSON mapping leaves out.
type traceResponse struct {
	PartialSuccess partialSuccess `json:"partialSuccess"`
}

type partialSuccess struct {
	ErrorMessage string `json:"errorMessage,omitempty"`
}

// ingest answers the request; a returned error is an unexpected failure, answered 503 by the caller.
func (h *Handler) ingest(w http.ResponseWriter, r *http.Request, format WireFormat, known bool) error {
	ctx := r.Context()
	answer := format
	if !known {
		answer = FormatJSON
	}
	key, err := h.authenticate(w, r, "/v1/traces", answer)
	if key == nil {
		return err
	}
	// The key is checked before the content type on purpose: a client check sends a text/plain body and reads 401
	// (bad key) or 415 (good key) without ingesting anything.
	if !known {
		fail(w, FormatJSON, http.StatusUnsupportedMediaType, wire.RPCInvalidArgument, "Content-Type must be application/x-protobuf or application/json")
		return nil
	}
	gzipped, ok := contentEncoding(w, r, format)
	if !ok {
		return nil
	}
	leftOut, done, err := h.accept(w, r, format, chainOf(*key), gzipped)
	if done || err != nil {
		return err
	}
	h.touch(ctx, "/v1/traces", *key)
	succeed(w, format, leftOut.message(h.limits))
	return nil
}

// authenticate resolves the ingest key of a request. Without one it answers the 401, records the rejection and returns
// a nil key; an error is an unexpected failure that is not answered yet.
func (h *Handler) authenticate(w http.ResponseWriter, r *http.Request, route string, answer WireFormat) (*apikeys.Key, error) {
	ctx := r.Context()
	authorization := r.Header.Get("Authorization")
	key, err := h.keys.ResolveBearer(ctx, authorization)
	if err != nil {
		return nil, err
	}
	if key == nil {
		// Best effort and not waited for: lets the key list say why the data does not arrive, without making the 401
		// wait for (or fail on) the database.
		h.svc.bg.Spawn(ctx, backgroundTimeout, func(ctx context.Context) {
			if err := h.keys.RecordRejection(ctx, authorization); err != nil {
				h.log.Error("ingest: rejection not recorded", "route", route, "error", err)
			}
		})
		w.Header().Set("WWW-Authenticate", "Bearer")
		fail(w, answer, http.StatusUnauthorized, wire.RPCUnauthenticated, "unauthenticated")
		return nil, nil
	}
	if h.activity != nil {
		h.activity()
	}
	return key, nil
}

// contentEncoding reports whether the body is gzipped; ok is false when it answered an unsupported encoding.
func contentEncoding(w http.ResponseWriter, r *http.Request, format WireFormat) (gzipped, ok bool) {
	// An absent header is identity; an empty one is not, and repeated headers are joined with a comma.
	encoding := "identity"
	if values := r.Header.Values("Content-Encoding"); len(values) > 0 {
		encoding = strings.ToLower(strings.Join(values, ", "))
	}
	if encoding != "gzip" && encoding != "identity" {
		fail(w, format, http.StatusUnsupportedMediaType, wire.RPCInvalidArgument, "Content-Encoding must be gzip or identity")
		return false, false
	}
	return encoding == "gzip", true
}

func chainOf(key apikeys.Key) ledger.Context {
	return ledger.Context{TenantID: key.TenantID, ProjectID: key.ProjectID, EnvironmentID: key.EnvironmentID}
}

// touch records the use of the key. Best effort: a failure must not fail an accepted request.
func (h *Handler) touch(ctx context.Context, route string, key apikeys.Key) {
	if err := h.keys.Touch(ctx, key); err != nil {
		h.log.Error("ingest: last_used_at not updated", "route", route, "error", err)
	}
}

// accept reads, decodes and ingests the body. It returns what was left out of the request, and done true when it
// already answered with a client error.
func (h *Handler) accept(w http.ResponseWriter, r *http.Request, format WireFormat, chain ledger.Context, gzipped bool) (leftOut LeftOut, done bool, err error) {
	ctx := r.Context()
	// Read while the body arrives; used once the request is decoded. The channel is buffered: nobody has to receive.
	type stored struct {
		on  bool
		err error
	}
	storesText := make(chan stored, 1)
	go func() {
		on, err := h.svc.StoresText(ctx, chain)
		storesText <- stored{on, err}
	}()
	body, err := h.readBody(w, r, gzipped)
	if err == nil && body == nil {
		fail(w, format, http.StatusRequestEntityTooLarge, wire.RPCInvalidArgument, "request body too large")
		return leftOut, true, nil
	}
	var request *TraceRequest
	if err == nil {
		request, err = DecodeTraceRequest(body, format, h.limits)
	}
	if err == nil {
		st := <-storesText
		if st.err != nil {
			return leftOut, false, st.err
		}
		leftOut, err = h.svc.Ingest(ctx, chain, request, st.on, h.limits)
	}
	if err != nil {
		done, err = h.clientError(w, format, err)
	}
	return leftOut, done, err
}

// clientError answers a client mistake and reports whether it did; any other error is returned.
func (h *Handler) clientError(w http.ResponseWriter, format WireFormat, err error) (bool, error) {
	var tooLarge *TooLargeError
	var rejection *RejectionError
	switch {
	case errors.As(err, &tooLarge):
		fail(w, format, http.StatusRequestEntityTooLarge, wire.RPCInvalidArgument, tooLarge.Msg)
	case errors.Is(err, ledger.ErrBatchTooLarge):
		fail(w, format, http.StatusRequestEntityTooLarge, wire.RPCInvalidArgument, "batch is too large")
	case errors.As(err, &rejection):
		fail(w, format, http.StatusBadRequest, wire.RPCInvalidArgument, rejection.Msg)
	case errors.Is(err, ErrHardCap):
		w.Header().Set("Retry-After", strconv.Itoa(RetryAfterSeconds(time.Now())))
		fail(w, format, http.StatusTooManyRequests, wire.RPCResourceExhausted, "monthly span limit reached: ingest resumes at the start of next month (UTC)")
	default:
		return false, err
	}
	return true, nil
}

// readBody reads the request body and gunzips it when asked; nil when it is over the body limit (read or
// decompressed) or inflates over maxGzipRatio times. A RejectionError for a malformed gzip body.
func (h *Handler) readBody(w http.ResponseWriter, r *http.Request, gzipped bool) ([]byte, error) {
	limit := h.limits.MaxBodyBytes
	if r.ContentLength > limit {
		return nil, nil
	}
	wire, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return nil, nil
		}
		return nil, err
	}
	if !gzipped {
		return wire, nil
	}
	zr, err := gzip.NewReader(bytes.NewReader(wire))
	if err != nil {
		return nil, reject("malformed gzip body")
	}
	body, err := io.ReadAll(io.LimitReader(zr, limit+1))
	if err != nil {
		return nil, reject("malformed gzip body")
	}
	if int64(len(body)) > limit || (len(body) > ratioFloorBytes && len(body) > len(wire)*maxGzipRatio) {
		return nil, nil
	}
	return body, nil
}

type whoamiBody struct {
	Project struct {
		Name string `json:"name"`
	} `json:"project"`
	Environment struct {
		Name string `json:"name"`
		Kind string `json:"kind"`
	} `json:"environment"`
	LastEventAt *string `json:"lastEventAt"`
}

// whoami answers which project and environment an API key targets, and when data last arrived there. Same auth as
// traces; read-only, it ingests nothing and does not touch last_used_at.
func (h *Handler) whoami(w http.ResponseWriter, r *http.Request) {
	// The answer is about one key and one moment: no cache or proxy may keep it.
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	key, err := h.keys.ResolveBearer(ctx, r.Header.Get("Authorization"))
	if err == nil && key == nil {
		httpserver.RefuseKey(w)
		return
	}
	var who apikeys.Whoami
	if err == nil {
		who, err = h.keys.Whoami(ctx, *key)
	}
	if err != nil {
		h.log.Error("whoami: unavailable", "route", "/v1/whoami", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, wire.RPCStatus{Code: wire.RPCUnavailable, Message: "temporarily unavailable"})
		return
	}
	var out whoamiBody
	out.Project.Name = who.Project
	out.Environment.Name = who.Environment
	out.Environment.Kind = who.Kind
	if who.LastEventAt != nil {
		text := wire.ISO(*who.LastEventAt)
		out.LastEventAt = &text
	}
	writeJSON(w, http.StatusOK, out)
}
