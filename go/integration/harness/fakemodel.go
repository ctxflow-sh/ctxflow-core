package harness

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// PrivateModels lets the server call a model on a loopback address, as the fake model is.
func PrivateModels() ServerOption { return WithEnv("CTXFLOW_ALLOW_PRIVATE_MODEL_ENDPOINTS", "1") }

// FakeModel is a model server that speaks the OpenAI chat completions format on a loopback address and keeps every
// request it gets. The server under test needs PrivateModels.
type FakeModel struct {
	url string

	mu       sync.Mutex
	answer   func(request string) string
	requests []string
	free     int
	gate     chan struct{}
}

// NewFakeModel starts a fake model. answer makes the content of the answer to a request body; nil answers every request
// with a valid verdict (JudgeAnswer).
func NewFakeModel(t testing.TB, answer func(request string) string) *FakeModel {
	t.Helper()
	if answer == nil {
		answer = JudgeAnswer
	}
	f := &FakeModel{answer: answer}
	server := httptest.NewServer(http.HandlerFunc(f.serve))
	f.url = server.URL + "/v1"
	t.Cleanup(server.Close)
	t.Cleanup(f.Release) // runs first: Close waits for the held requests
	return f
}

// JudgeAnswer is a valid verdict for the value type that the schema of the request asks for.
func JudgeAnswer(request string) string {
	if strings.Contains(request, "dislike") {
		return `{"reason":"the answer fits the question","value":"like"}`
	}
	return `{"reason":"the answer fits the question","value":0.75}`
}

// Hold makes the model answer the next n requests and keep every later one open until Release.
func (f *FakeModel) Hold(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.free, f.gate = n, make(chan struct{})
}

// Release answers the held requests and ends the hold.
func (f *FakeModel) Release() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gate != nil {
		close(f.gate)
		f.gate = nil
	}
}

// Requests are the request bodies received so far.
func (f *FakeModel) Requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

// take keeps the request and returns what to wait for before answering it (nil: nothing).
func (f *FakeModel) take(request string) chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, request)
	if f.gate == nil {
		return nil
	}
	if f.free > 0 {
		f.free--
		return nil
	}
	return f.gate
}

func (f *FakeModel) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"fake-model","object":"model"}]}`)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil || !strings.HasSuffix(r.URL.Path, "/chat/completions") {
		http.NotFound(w, r)
		return
	}
	if gate := f.take(string(body)); gate != nil {
		select {
		case <-gate:
		case <-r.Context().Done():
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	content, err := json.Marshal(f.answer(string(body)))
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, `{"id":"chatcmpl-fake","object":"chat.completion","created":1,"model":"fake-model",
		"choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":%s}}],
		"usage":{"prompt_tokens":100,"completion_tokens":10,"total_tokens":110}}`, content)
}
