package spa

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	assetsPrefix = "/assets/"
	indexFile    = "index.html"
	// hashedMaxAge is the life of the hashed build assets: a new build changes their names.
	hashedMaxAge = 365 * 24 * time.Hour
	// publicMaxAge is the life of the other static files (favicons, manifest, brand images).
	publicMaxAge = time.Hour
)

// Handler serves the web app.
type Handler struct {
	files fs.FS
	etags sync.Map // file name -> fileTag
}

// fileTag caches the ETag of a file until its size or modification time changes.
type fileTag struct {
	size int64
	mod  time.Time
	etag string
}

// New returns the handler of the web app files (see Files).
func New(files fs.FS) *Handler { return &Handler{files: files} }

// Wrap runs the middleware of the page requests before next, in the order of the Node server: the retired routes
// answer 410 for any method, then GET and HEAD redirect the legacy page routes. Everything else goes to next.
func (h *Handler) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.EscapedPath()
		if isRetired(p) {
			writeRetired(w, p)
			return
		}
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			if target := legacyDocsTarget(p); target != "" {
				redirect(w, target, http.StatusMovedPermanently)
				return
			}
			if target := legacyViewTarget(p, r.URL.RawQuery); target != "" {
				redirect(w, target, http.StatusMovedPermanently)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// ServeHTTP answers a request that no API route matched: a static file, the app shell for a deep link, or a 404.
// It is the fallback of the router (api.Config.Fallback) and never sees a path under /api or /v1.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || serverDocuments.MatchString(r.URL.Path) {
		writeNotFound(w, r)
		return
	}
	if name := cleanAssetPath(r.URL.Path); name != "" && name != indexFile {
		if h.serveFile(w, r, name) {
			return
		}
		if strings.HasPrefix(r.URL.Path, assetsPrefix) {
			// A missing build asset is a 404, never the app shell (a stale page asks for old hashes).
			writeNotFound(w, r)
			return
		}
	}
	accept := r.Header.Values("Accept")
	if !acceptsHTML(strings.Join(accept, ", "), len(accept) > 0) {
		writeNotFound(w, r)
		return
	}
	index, err := fs.ReadFile(h.files, indexFile)
	if err != nil {
		writeNotFound(w, r)
		return
	}
	hd := w.Header()
	hd.Set("Content-Type", "text/html; charset=utf-8")
	hd.Set("Cache-Control", "no-cache")
	// The same URL answers 404 JSON to a client that does not accept HTML.
	hd.Set("Vary", "Accept")
	hd.Set("Content-Length", strconv.Itoa(len(index)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(index) // the client is gone when this fails; nothing to do
	}
}

// serveFile answers with the static file name and reports whether there was one.
func (h *Handler) serveFile(w http.ResponseWriter, r *http.Request, name string) bool {
	f, err := h.files.Open(name)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		data, err := io.ReadAll(f)
		if err != nil {
			return false
		}
		rs = bytes.NewReader(data)
	}
	etag, ok := h.etagOf(name, info, rs)
	if !ok {
		return false
	}
	maxAge := publicMaxAge
	if strings.HasPrefix("/"+name, assetsPrefix) {
		maxAge = hashedMaxAge
	}
	hd := w.Header()
	hd.Set("Cache-Control", "public, max-age="+strconv.Itoa(int(maxAge.Seconds()))+", immutable")
	hd.Set("ETag", etag)
	http.ServeContent(w, r, path.Base(name), info.ModTime(), rs)
	return true
}

// etagOf returns the ETag of a file: its size and a hash of its content, computed once per version of the file.
func (h *Handler) etagOf(name string, info fs.FileInfo, rs io.ReadSeeker) (string, bool) {
	if v, ok := h.etags.Load(name); ok {
		if t, ok := v.(fileTag); ok && t.size == info.Size() && t.mod.Equal(info.ModTime()) {
			return t.etag, true
		}
	}
	sum := sha256.New()
	if _, err := io.Copy(sum, rs); err != nil {
		return "", false
	}
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return "", false
	}
	etag := `"` + strconv.FormatInt(info.Size(), 16) + "-" + hex.EncodeToString(sum.Sum(nil))[:27] + `"`
	h.etags.Store(name, fileTag{size: info.Size(), mod: info.ModTime(), etag: etag})
	return etag, true
}

// writeRetired answers a retired route: the error envelope under /api, a short JSON body elsewhere.
func writeRetired(w http.ResponseWriter, p string) {
	hd := w.Header()
	hd.Set("Content-Type", "application/json")
	if isAPIPath(p) {
		hd.Set("Cache-Control", "private, no-store")
		hd.Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusGone)
		writeJSON(w, retiredEnvelope{Defined: false, Code: "GONE", Status: http.StatusGone, Message: retiredMessage})
		return
	}
	hd.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusGone)
	writeJSON(w, retiredBody{StatusCode: http.StatusGone, Message: retiredMessage})
}

// writeNotFound answers the 404 of a page request, with the JSON error body of the Node server.
func writeNotFound(w http.ResponseWriter, r *http.Request) {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	hd := w.Header()
	hd.Set("Content-Type", "application/json")
	hd.Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusNotFound)
	// The shape and the indentation of Nitro's error page for a client that wants JSON.
	body, _ := json.MarshalIndent(notFoundBody{
		Error: true, URL: scheme + "://" + r.Host + r.URL.RequestURI(),
		StatusCode: http.StatusNotFound, StatusMessage: "Not Found", Message: "Not Found",
	}, "", "  ") // a struct of plain fields always marshals
	_, _ = w.Write(body)
}

// retiredEnvelope is the error envelope of the API (see internal/platform/api); retiredBody is the body outside it.
type retiredEnvelope struct {
	Defined bool   `json:"defined"`
	Code    string `json:"code"`
	Status  int    `json:"status"`
	Message string `json:"message"`
}

type retiredBody struct {
	StatusCode int    `json:"statusCode"`
	Message    string `json:"message"`
}

type notFoundBody struct {
	Error         bool   `json:"error"`
	URL           string `json:"url"`
	StatusCode    int    `json:"statusCode"`
	StatusMessage string `json:"statusMessage"`
	Message       string `json:"message"`
}

func redirect(w http.ResponseWriter, target string, code int) {
	w.Header().Set("Location", target)
	w.WriteHeader(code)
}

func writeJSON(w http.ResponseWriter, v any) {
	body, _ := json.Marshal(v) // structs of plain fields always marshal
	_, _ = w.Write(body)       // the client is gone when this fails; nothing to do
}

// cleanAssetPath turns a request path into a slash-separated file name inside the web app, or "" when it names
// nothing safe (a dot segment, a backslash, a NUL).
func cleanAssetPath(path string) string {
	p, err := url.PathUnescape(path)
	if err != nil || strings.ContainsAny(p, "\\\x00") {
		return ""
	}
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		return ""
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return ""
		}
	}
	return p
}
