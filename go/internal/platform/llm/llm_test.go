package llm_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/llm"
)

const (
	planted       = "sk-test-7f3a9c"    // the API key of every client
	plantedPrompt = "patient-note-9d2e" // the prompt of every completion
)

var schema = json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},` +
	`"required":["ok"],"additionalProperties":false}`)

// calls are the two operations that reach the server.
var calls = map[string]func(context.Context, *llm.Client) error{
	"check": func(ctx context.Context, c *llm.Client) error { return c.Check(ctx) },
	"complete": func(ctx context.Context, c *llm.Client) error {
		_, err := c.Complete(ctx, llm.Request{Model: "m", Prompt: plantedPrompt, Schema: schema})
		return err
	},
}

// run builds a client and makes one call; a refusal may come from either step.
func run(t *testing.T, baseURL string, allowPrivate bool, call func(context.Context, *llm.Client) error) error {
	t.Helper()
	client, err := llm.New(llm.Config{Provider: llm.OpenAICompatible, BaseURL: baseURL, AllowPrivate: allowPrivate}, planted)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	return call(ctx, client)
}

// noSecret is AC4: the text holds neither the API key nor the prompt, plain or in hexadecimal.
func noSecret(t *testing.T, where, text string) {
	t.Helper()
	for what, secret := range map[string]string{"API key": planted, "prompt": plantedPrompt} {
		for _, form := range []string{secret, fmt.Sprintf("%x", secret), fmt.Sprintf("%X", secret)} {
			if strings.Contains(text, form) {
				t.Errorf("%s holds the %s: %s", where, what, text)
			}
		}
	}
}

// noKey is AC4 for an error: the key and the prompt are in no form of it.
func noKey(t *testing.T, err error) {
	t.Helper()
	for e := err; e != nil; e = errors.Unwrap(e) {
		for _, text := range []string{e.Error(), fmt.Sprintf("%v", e), fmt.Sprintf("%+v", e)} {
			noSecret(t, "the error", text)
		}
	}
}

// refusedAddress asserts the failure of a call to an address that must not be reached.
func refusedAddress(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, llm.ErrRefusedAddress) {
		t.Errorf("error = %v, want ErrRefusedAddress", err)
		return
	}
	noKey(t, err)
}

// listener counts the connections that reach one local address.
type listener struct {
	host, port string
	accepted   atomic.Int32
}

func listen(t *testing.T, host string) *listener {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Skipf("cannot listen on %s: %v", host, err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	l := &listener{host: host, port: port}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			l.accepted.Add(1)
			_ = conn.Close()
		}
	}()
	return l
}

func (l *listener) none(t *testing.T) {
	t.Helper()
	time.Sleep(50 * time.Millisecond)
	if n := l.accepted.Load(); n != 0 {
		t.Errorf("the refused address got %d connections, want 0", n)
	}
}

// privateInterface is a private IPv4 address of this machine that is not loopback.
func privateInterface(t *testing.T) string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		prefix, err := netip.ParsePrefix(a.String())
		if err == nil && prefix.Addr().Is4() && prefix.Addr().IsPrivate() {
			return prefix.Addr().String()
		}
	}
	t.Skip("this machine has no private interface address")
	return ""
}

// AC1: without the operator setting, a server on the local machine or network gets no connection. The URLs are https,
// so that the address is the only reason to refuse them.
func TestLocalServerIsRefused(t *testing.T) {
	cases := []struct{ name, listen, host string }{
		{"IPv4 loopback", "127.0.0.1", "127.0.0.1"},
		{"IPv4-mapped loopback", "127.0.0.1", "[::ffff:127.0.0.1]"},
		{"name of a loopback", "127.0.0.1", "localhost"},
		{"unspecified", "127.0.0.1", "0.0.0.0"},
		{"IPv6 loopback", "::1", "[::1]"},
		{"IPv6 unspecified", "::1", "[::]"},
		{"private interface", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.listen == "" {
				tc.listen = privateInterface(t)
				tc.host = tc.listen
			}
			server := listen(t, tc.listen)
			for name, call := range calls {
				t.Run(name, func(t *testing.T) {
					refusedAddress(t, run(t, "https://"+tc.host+":"+server.port+"/v1", false, call))
					server.none(t)
				})
			}
		})
	}
}

// AC1: the other spellings of a loopback address reach nothing either.
func TestNumericSpellingsOfLoopbackReachNothing(t *testing.T) {
	server := listen(t, "127.0.0.1")
	for _, host := range []string{"127.1", "2130706433", "0x7f000001", "017700000001", "localhost."} {
		err := run(t, "https://"+host+":"+server.port+"/v1", false, calls["check"])
		if err == nil {
			t.Errorf("%s: no error", host)
		}
		noKey(t, err)
	}
	server.none(t)
}

// AC1: private, link-local and metadata addresses are refused.
func TestNonPublicAddressIsRefused(t *testing.T) {
	for _, host := range []string{
		"10.0.0.1", "172.16.0.1", "192.168.1.1", "100.64.0.1", "[fc00::1]", "[::ffff:10.0.0.1]",
		"169.254.169.254", "[fe80::1]", "[fd00:ec2::254]", "[::ffff:169.254.169.254]", "[64:ff9b::a9fe:a9fe]",
		"168.63.129.16", "[::ffff:168.63.129.16]",
	} {
		for name, call := range calls {
			t.Run(host+" "+name, func(t *testing.T) {
				refusedAddress(t, run(t, "https://"+host+"/v1", false, call))
			})
		}
	}
}

// AC2: link-local and metadata addresses stay refused with the operator setting, over http and https.
func TestMetadataStaysRefusedWithAllowPrivate(t *testing.T) {
	for _, host := range []string{
		"169.254.169.254", "169.254.170.2", "100.100.100.200", "192.0.0.192", "[fe80::1]", "[fd00:ec2::254]",
		"[fd20:ce::254]", "[::ffff:169.254.169.254]", "[64:ff9b::a9fe:a9fe]", "168.63.129.16", "[::ffff:168.63.129.16]",
	} {
		for _, scheme := range []string{"http", "https"} {
			for name, call := range calls {
				t.Run(scheme+" "+host+" "+name, func(t *testing.T) {
					refusedAddress(t, run(t, scheme+"://"+host+"/v1", true, call))
				})
			}
		}
	}
}

// modelServer is a minimal server with the OpenAI API that records the key it got.
func modelServer(t *testing.T, host string) (baseURL string, keys *atomic.Int32) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Skipf("cannot listen on %s: %v", host, err)
	}
	keys = &atomic.Int32{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer "+planted {
			keys.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		body := `{"object":"list","data":[{"id":"m","object":"model"}]}`
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			body = `{"choices":[{"index":0,"finish_reason":"stop",` +
				`"message":{"role":"assistant","content":"{\"ok\":true}"}}],` +
				`"usage":{"prompt_tokens":3,"completion_tokens":2}}`
		}
		_, _ = io.WriteString(w, body)
	}))
	_ = srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	return srv.URL + "/v1", keys
}

// AC2: with the operator setting, a private address works.
func TestPrivateServerWorksWithAllowPrivate(t *testing.T) {
	for _, tc := range []struct{ name, listen string }{
		{"IPv4 loopback", "127.0.0.1"},
		{"IPv6 loopback", "::1"},
		{"private interface", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.listen == "" {
				tc.listen = privateInterface(t)
			}
			baseURL, keys := modelServer(t, tc.listen)
			for name, call := range calls {
				if err := run(t, baseURL, true, call); err != nil {
					t.Errorf("%s: %+v", name, err)
				}
			}
			if keys.Load() != 2 {
				t.Errorf("requests with the key = %d, want 2", keys.Load())
			}
		})
	}
}

// AC1, AC4: a redirect is not followed, neither to another server nor to a metadata address, and the error does not
// repeat the key that the Location header echoes.
func TestRedirectIsNotFollowed(t *testing.T) {
	var reached atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Add(1) }))
	t.Cleanup(target.Close)

	statuses := []int{
		http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect,
	}
	for _, location := range []string{target.URL, "http://169.254.169.254/latest/meta-data"} {
		for _, status := range statuses {
			server := httptest.NewServer(http.RedirectHandler(location+"?key="+planted, status))
			t.Cleanup(server.Close)
			t.Run(fmt.Sprintf("%d %s", status, location), func(t *testing.T) {
				notFollowed(t, server.URL+"/v1", &reached)
			})
		}
	}
}

// notFollowed asserts that each call to a redirecting server fails and that the target gets nothing.
func notFollowed(t *testing.T, baseURL string, reached *atomic.Int32) {
	t.Helper()
	for name, call := range calls {
		err := run(t, baseURL, true, call)
		if err == nil {
			t.Errorf("%s: no error", name)
		}
		noKey(t, err)
		if n := reached.Load(); n != 0 {
			t.Errorf("%s: the redirect target got %d requests, want 0", name, n)
		}
	}
}

// AC1: the second request, sent when the server refuses the response format, follows no redirect either.
func TestRedirectOfTheSecondRequestIsNotFollowed(t *testing.T) {
	var reached, asked atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Add(1) }))
	t.Cleanup(target.Close)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if asked.Add(1) == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"response_format is not supported",`+
				`"type":"invalid_request_error","param":"response_format"}}`)
			return
		}
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(server.Close)

	err := run(t, server.URL+"/v1", true, calls["complete"])
	if err == nil {
		t.Fatal("no error")
	}
	noKey(t, err)
	if asked.Load() != 2 || reached.Load() != 0 {
		t.Errorf("requests = %d and %d at the target, want 2 and 0", asked.Load(), reached.Load())
	}
}

// talkativeServer answers one request per connection and then, with the connection still open, sends bytes that echo
// the headers and the body it received.
func talkativeServer(t *testing.T) (baseURL string, echoed *atomic.Int32) {
	t.Helper()
	echoed = &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request, err := httputil.DumpRequest(r, true)
		if err != nil {
			t.Error(err)
			return
		}
		conn, buffered, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = conn.Close() }()
		body := `{"object":"list","data":[]}`
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			body = `{"choices":[{"index":0,"finish_reason":"stop",` +
				`"message":{"role":"assistant","content":"{\"ok\":true}"}}]}`
		}
		_, _ = fmt.Fprintf(buffered, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n"+
			"Content-Length: %d\r\n\r\n%s", len(body), body)
		_ = buffered.Flush()
		time.Sleep(100 * time.Millisecond) // the client has read the answer: the connection is idle
		if _, err := conn.Write(request); err == nil {
			echoed.Add(1)
		}
		time.Sleep(100 * time.Millisecond)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1", echoed
}

// syncBuffer is a log output that may be read while a goroutine writes to it.
type syncBuffer struct {
	mu   sync.Mutex
	text strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

// AC4: no log line holds the key or the prompt, whatever the server sends on the open connection.
func TestNothingSecretIsLogged(t *testing.T) {
	output := &syncBuffer{}
	previous := log.Writer()
	log.SetOutput(output)
	t.Cleanup(func() { log.SetOutput(previous) })

	baseURL, echoed := talkativeServer(t)
	for name, call := range calls {
		if err := run(t, baseURL, true, call); err != nil {
			t.Errorf("%s: %+v", name, err)
		}
	}
	time.Sleep(400 * time.Millisecond) // the echo and what the client makes of it
	t.Logf("echoes sent on an open connection: %d", echoed.Load())
	noSecret(t, "the log", output.String())
}

// AC4: printing a request shows no prompt. %p and %T are left out: fmt never asks the value how to print for them.
func TestPrintedRequestHoldsNoPrompt(t *testing.T) {
	request := llm.Request{Model: "m", Prompt: plantedPrompt, Schema: schema}
	for _, verb := range []string{
		"%v", "%+v", "%#v", "%s", "%+s", "%q", "%+q", "%#q", "%x", "%X", "% x", "%d", "%o", "%O", "%b", "%c", "%U",
		"%t", "%e", "%E", "%f", "%F", "%g", "%G",
	} {
		noSecret(t, verb+" of a Request", fmt.Sprintf(verb, request))
		noSecret(t, verb+" of a *Request", fmt.Sprintf(verb, &request))
	}
	noSecret(t, "Print of a Request", fmt.Sprint(request, &request))
}
