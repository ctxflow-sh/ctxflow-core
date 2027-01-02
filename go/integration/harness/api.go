package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Credential authenticates an API call: a session cookie (a Cookie header value) or a Bearer secret. The zero value
// is a Bearer call with an empty secret; use Anonymous for a browser call with no session.
type Credential struct {
	Cookie string
	Bearer string
	// Anonymous is a call with no credential at all, from a browser of the same origin (it carries Origin only).
	Anonymous bool
}

// Anonymous is the credential of a call with no session and no key.
var Anonymous = Credential{Anonymous: true}

// Resp is the answer to a request of the harness.
type Resp struct {
	Status int
	Header http.Header
	// Body is the raw body.
	Body []byte

	method string
	target string
}

// Map decodes the JSON body as an object.
func (r Resp) Map(t testing.TB) map[string]any {
	t.Helper()
	return Decode[map[string]any](t, r)
}

// Decode unmarshals the JSON body into a T and fails the test, with the body, when it is not JSON of that shape.
func Decode[T any](t testing.TB, r Resp) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(r.Body, &v); err != nil {
		t.Fatalf("%s %s -> %d: body is not the expected JSON: %v\n%s", r.method, r.target, r.Status, err, r.Body)
	}
	return v
}

// IsJSON reports whether the Content-Type of the answer is JSON.
func (r Resp) IsJSON() bool { return strings.Contains(r.Header.Get("Content-Type"), "json") }

// do sends a request and reads the whole answer.
func do(t testing.TB, method, target string, header http.Header, body []byte) Resp {
	t.Helper()
	return doWith(t, http.DefaultClient, method, target, header, body)
}

// doWith is do with the given client.
func doWith(t testing.TB, client *http.Client, method, target string, header http.Header, body []byte) Resp {
	t.Helper()
	r, err := send(client, method, target, header, body)
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	return r
}

// send sends a request and reads the whole answer; it returns an error instead of failing a test, so that a goroutine
// may use it.
func send(client *http.Client, method, target string, header http.Header, body []byte) (Resp, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return Resp{}, err
	}
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return Resp{}, serverGone(req.URL.Host, err)
	}
	defer drain(resp.Body)
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return Resp{}, serverGone(req.URL.Host, fmt.Errorf("read body: %w", err))
	}
	return Resp{Status: resp.StatusCode, Header: resp.Header, Body: data, method: method, target: target}, nil
}

// API sends one request to the API with a cookie or a Bearer credential. A cookie request carries the Origin the CSRF
// middleware expects; a Bearer request carries neither cookie nor Origin. A non-nil body is sent as JSON.
func API(t testing.TB, s *Server, cred Credential, method, path string, body any) Resp {
	t.Helper()
	return APIWithHeaders(t, s, cred, nil, method, path, body)
}

// APIWithHeaders is API with extra request headers (for example the client address header of a server that trusts it).
func APIWithHeaders(t testing.TB, s *Server, cred Credential, extra map[string]string, method, path string, body any) Resp {
	t.Helper()
	h := http.Header{}
	switch {
	case cred.Cookie != "":
		h.Set("Cookie", cred.Cookie)
		h.Set("Origin", s.BaseURL)
	case cred.Anonymous:
		h.Set("Origin", s.BaseURL)
	default:
		h.Set("Authorization", "Bearer "+cred.Bearer)
	}
	for k, v := range extra {
		h.Set(k, v)
	}
	var data []byte
	if body != nil {
		var err error
		if data, err = json.Marshal(body); err != nil {
			t.Fatalf("%s %s: encode body: %v", method, path, err)
		}
		h.Set("Content-Type", "application/json")
	}
	return do(t, method, s.BaseURL+path, h, data)
}

// Get is API with the GET method.
func Get(t testing.TB, s *Server, cred Credential, path string) Resp {
	t.Helper()
	return API(t, s, cred, http.MethodGet, path, nil)
}

// GetJSON GETs a route as cred, requires 200 and decodes the JSON body into a T.
func GetJSON[T any](t testing.TB, s *Server, cred Credential, path string) T {
	t.Helper()
	r := Get(t, s, cred, path)
	if r.Status != http.StatusOK {
		t.Fatalf("GET %s -> %d: %s", path, r.Status, r.Body)
	}
	return Decode[T](t, r)
}

// Raw sends a request with exactly the given headers and body (API always sends a valid Origin for a cookie).
// A nil body sends none.
func Raw(t testing.TB, s *Server, method, path string, headers map[string]string, body []byte) Resp {
	t.Helper()
	h := http.Header{}
	for k, v := range headers {
		h.Set(k, v)
	}
	return do(t, method, s.BaseURL+path, h, body)
}

// OK requires status 200, checks the body against go/openapi.json and decodes it into a T.
func OK[T any](t testing.TB, r Resp) T {
	t.Helper()
	r.RequireStatus(t, http.StatusOK).ValidateContract(t)
	return Decode[T](t, r)
}

// OKExact is OK for a body the test compares whole: the JSON may hold no field that T does not name, so that a field
// the server adds fails the test.
func OKExact[T any](t testing.TB, r Resp) T {
	t.Helper()
	r.RequireStatus(t, http.StatusOK).ValidateContract(t)
	var v T
	dec := json.NewDecoder(bytes.NewReader(r.Body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("%s %s -> %d: body is not exactly the expected JSON: %v\n%s", r.method, r.target, r.Status, err, r.Body)
	}
	return v
}

// JSON is the JSON text of v.
func JSON(t testing.TB, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	return string(data)
}

// DecodeJSON unmarshals JSON text into v and fails the test when it is not JSON of that shape.
func DecodeJSON(t testing.TB, text string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(text), v); err != nil {
		t.Fatalf("not the expected JSON: %v\n%s", err, text)
	}
}

// IDOf is the id of the object an answer carries; the test fails when it has none.
func IDOf(t testing.TB, r Resp) string {
	t.Helper()
	id := Decode[struct {
		ID string `json:"id"`
	}](t, r).ID
	if id == "" {
		t.Fatalf("%s %s -> %d: body without id: %s", r.method, r.target, r.Status, r.Body)
	}
	return id
}
