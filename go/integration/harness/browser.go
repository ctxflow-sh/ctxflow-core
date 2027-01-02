package harness

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"testing"
)

// Browser keeps cookies as a browser does and never follows a redirect by itself: a test takes each step.
type Browser struct {
	client  *http.Client
	headers map[string]string
}

// NewBrowser is a browser with no cookie; headers go with every request (for example the client address header).
func NewBrowser(t testing.TB, headers map[string]string) *Browser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookie jar: %v", err)
	}
	client := &http.Client{Jar: jar, CheckRedirect: noFollow.CheckRedirect}
	return &Browser{client: client, headers: headers}
}

func (b *Browser) header() http.Header {
	h := http.Header{}
	for k, v := range b.headers {
		h.Set(k, v)
	}
	return h
}

// Get opens an absolute URL.
func (b *Browser) Get(t testing.TB, rawURL string) Resp {
	t.Helper()
	return doWith(t, b.client, http.MethodGet, rawURL, b.header(), nil)
}

// Post sends body as JSON to a route of s, with the Origin of its web app.
func (b *Browser) Post(t testing.TB, s *Server, path string, body any) Resp {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("POST %s: encode body: %v", path, err)
	}
	h := b.header()
	h.Set("Origin", s.BaseURL)
	h.Set("Content-Type", "application/json")
	return doWith(t, b.client, http.MethodPost, s.BaseURL+path, h, data)
}
