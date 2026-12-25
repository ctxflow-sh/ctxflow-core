package prompts

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/apikeys"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/background"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/httpserver"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

const (
	// downloadPrefix is the path of the download route before the name of the prompt.
	downloadPrefix = "/v1/prompts/"
	// touchTimeout bounds the write that marks a key as used.
	touchTimeout = 10 * time.Second
)

// IngestKeys is what the download needs of the ingest keys.
type IngestKeys interface {
	// ResolveBearer resolves the key of an `Authorization` header value; nil when there is no usable key.
	ResolveBearer(ctx context.Context, authorization string) (*apikeys.Key, error)
	// TouchOnceAMinute marks the key as used, at most once a minute.
	TouchOnceAMinute(ctx context.Context, key apikeys.Key) error
}

type downloadBody struct {
	Name     string            `json:"name"`
	Seed     string            `json:"seed"`
	Variants []downloadVariant `json:"variants"`
}

type downloadVariant struct {
	Version int32  `json:"version"`
	Weight  int32  `json:"weight"`
	Text    string `json:"text"`
}

type download struct {
	svc  *Service
	keys IngestKeys
	// bg tracks the writes that outlive their request.
	bg  *background.Group
	log *slog.Logger
}

// RegisterDownload mounts GET /v1/prompts/{name}, the route an application downloads its prompts from. It is
// authenticated by the ingest key, so it is mounted with guard.None and checks the key itself. Its only write marks
// an accepted key as used.
func RegisterDownload(a *api.API, s *Service, keys IngestKeys, bg *background.Group, log *slog.Logger) {
	d := &download{svc: s, keys: keys, bg: bg, log: log}
	api.Raw(a, http.MethodGet, downloadPrefix+"{name}", guard.None(), func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) {
		d.serve(w, r)
	})
}

func (d *download) serve(w http.ResponseWriter, r *http.Request) {
	// An error is about one key and one moment: nothing may keep it.
	w.Header().Set("Cache-Control", "no-store")
	err := d.answer(w, r)
	if err == nil {
		return
	}
	// The request context ends when the client goes away or closes its side of the connection: not a server fault.
	// It may still be reading, so it gets the same answer as any other failure.
	if errors.Is(err, context.Canceled) {
		d.log.Info("request cancelled by the client", "operation", r.Method+" "+downloadPrefix+"{name}")
	} else {
		d.log.Error("prompt download: unavailable", "error", err)
	}
	httpserver.WriteJSON(w, http.StatusServiceUnavailable,
		wire.RPCStatus{Code: wire.RPCUnavailable, Message: "temporarily unavailable"})
}

// answer answers the request; a returned error is an unexpected failure that is not answered yet.
func (d *download) answer(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	key, err := d.keys.ResolveBearer(ctx, r.Header.Get("Authorization"))
	if err != nil {
		return err
	}
	if key == nil {
		w.Header().Set("WWW-Authenticate", "Bearer")
		httpserver.WriteJSON(w, http.StatusUnauthorized, wire.RPCStatus{Code: wire.RPCUnauthenticated, Message: "unauthenticated"})
		return nil
	}
	name := strings.TrimPrefix(r.URL.Path, downloadPrefix)
	target := Target{TenantID: key.TenantID, ProjectID: key.ProjectID, EnvironmentID: key.EnvironmentID}
	live, err := d.svc.LiveTexts(ctx, target, name)
	if err != nil {
		return err
	}
	// Once the answer is written: the key was accepted and its request served.
	defer d.touch(ctx, *key)
	if len(live) == 0 {
		httpserver.WriteJSON(w, http.StatusNotFound, wire.RPCStatus{Code: wire.RPCNotFound, Message: "prompt not found"})
		return nil
	}
	return writeTagged(w, r, downloadBody{
		Name: name, Seed: live[0].Seed,
		Variants: slicesx.Map(live, func(v LiveTextsRow) downloadVariant {
			return downloadVariant{Version: v.Version, Weight: v.Weight, Text: v.Text}
		}),
	})
}

// touch marks the key as used without the request waiting for it. Best effort: a failure is only logged.
func (d *download) touch(parent context.Context, key apikeys.Key) {
	d.bg.Spawn(parent, touchTimeout, func(ctx context.Context) {
		if err := d.keys.TouchOnceAMinute(ctx, key); err != nil {
			d.log.Error("prompt download: last_used_at not updated", "error", err)
		}
	})
}

// writeTagged answers 200 with body and a strong ETag of its bytes, or 304 without it when the client has them.
func writeTagged(w http.ResponseWriter, r *http.Request, body any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	tag := `"` + base64.RawURLEncoding.EncodeToString(sum[:]) + `"`
	// A client may keep the answer, but asks again before each use.
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("ETag", tag)
	if matchesTag(r.Header.Values("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return nil
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	// A failed write means the client is gone: nothing to answer.
	_, _ = w.Write(data)
	return nil
}
