package cli

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"
)

const (
	// loginWait is the longest login waits for the browser.
	loginWait = 10 * time.Minute

	callbackPath = "/callback"
	// The limits of the local server, which anything on the computer can reach while it waits.
	callbackRead   = 10 * time.Second
	callbackHeader = 16 << 10
	// callbackClose is the longest the server takes to finish its last answer.
	callbackClose = 2 * time.Second
)

// callback is the local server that the browser comes back to from the authorization server.
type callback struct {
	// redirect is its address, the redirect_uri of the authorization request.
	redirect string
	state    string
	// retry is the command that starts another sign-in.
	retry  string
	server *http.Server
	// visits takes the first request that carries the state, and claimed is set once it came.
	visits  chan visit
	claimed atomic.Bool
}

// visit is the browser at the callback: the query it came with, and where the page it is waiting for goes.
type visit struct {
	query url.Values
	page  chan answerPage
}

// answerPage is what the browser shows.
type answerPage struct {
	status int
	Title  string
	Text   string
	Note   string
}

var answerTemplate = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<style>body{font-family:system-ui,sans-serif;max-width:32rem;margin:20vh auto;padding:0 1rem;line-height:1.5}</style>
</head>
<body>
<h1>{{.Title}}</h1>
<p>{{.Text}}</p>
{{with .Note}}<p>{{.}}</p>{{end}}
</body>
</html>
`))

// notCompleted is the page of a sign-in that failed; retry is the command that starts another one.
func notCompleted(status int, reason, retry string) answerPage {
	return answerPage{
		status: status, Title: "Sign-in was not completed", Text: reason,
		Note: "Go back to the terminal and run " + retry + " again.",
	}
}

// listen starts the local server on a free port of the loopback address. state is what the request must carry.
func listen(ctx context.Context, state, retry string) (*callback, error) {
	var config net.ListenConfig
	listener, err := config.Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, &failure{status: exitFailed, message: fmt.Sprintf("listen for the browser: %v", err)}
	}
	c := &callback{redirect: "http://" + listener.Addr().String() + callbackPath, state: state, retry: retry, visits: make(chan visit, 1)}
	c.server = &http.Server{
		Handler: c, ReadHeaderTimeout: callbackRead, ReadTimeout: callbackRead, MaxHeaderBytes: callbackHeader,
		ErrorLog: log.New(io.Discard, "", 0),
	}
	c.server.SetKeepAlivesEnabled(false)
	go func() { _ = c.server.Serve(listener) }()
	return c, nil
}

func (c *callback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path != callbackPath:
		http.NotFound(w, r)
		return
	case r.Method != http.MethodGet:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	query := r.URL.Query()
	if subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(c.state)) != 1 {
		show(w, notCompleted(http.StatusBadRequest, "This address does not belong to the sign-in that is under way.", c.retry))
		return
	}
	if !c.claimed.CompareAndSwap(false, true) {
		show(w, notCompleted(http.StatusConflict, "This sign-in was already answered.", c.retry))
		return
	}
	v := visit{query: query, page: make(chan answerPage, 1)}
	c.visits <- v
	select {
	case p := <-v.page:
		show(w, p)
	case <-r.Context().Done():
	}
}

// show writes a page, which loads nothing and is not kept.
func show(w http.ResponseWriter, p answerPage) {
	header := w.Header()
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("Cache-Control", "no-store")
	header.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(p.status)
	// A browser that went away is not an error of the sign-in.
	_ = answerTemplate.Execute(w, p)
}

// wait is the visit of the browser, or the failure of waiting longer than loginWait for it.
func (c *callback) wait(ctx context.Context) (visit, error) {
	ctx, cancel := context.WithTimeout(ctx, loginWait)
	defer cancel()
	select {
	case v := <-c.visits:
		return v, nil
	case <-ctx.Done():
		message := "the sign-in was canceled"
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			message = fmt.Sprintf("no answer from the browser in %s: run \"%s\" again", loginWait, c.retry)
		}
		return visit{}, &failure{status: exitCredential, message: message}
	}
}

// close stops the server, after the answer it is writing.
func (c *callback) close() {
	ctx, cancel := context.WithTimeout(context.Background(), callbackClose)
	defer cancel()
	if c.server.Shutdown(ctx) != nil {
		_ = c.server.Close()
	}
}
