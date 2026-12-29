package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"sync/atomic"
	"time"
)

// server is where the requests go and with what credential.
type server struct {
	// base is the URL of the server, and isDefault is set when the user named none.
	base      string
	isDefault bool
	// url is base followed by the base path of the API.
	url string
	// timeout is the longest a try may take, its answer included; zero is no limit.
	timeout    time.Duration
	credential credential
	userAgent  string
	// noRetry turns off the further tries, and notices is where each of them is announced.
	noRetry bool
	notices io.Writer
	client  *http.Client
	// login writes the command that signs in to this server, with the given flags.
	login func(flags ...string) string
}

// response is a complete answer of the server.
type response struct {
	status int
	header http.Header
	body   []byte
}

// defaultTimeout is over the time a server gives to a database query by default, so that its own error arrives first.
const defaultTimeout = 90 * time.Second

// newClient follows no redirect. The context of a request bounds its time.
func newClient() *http.Client {
	return &http.Client{
		Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// send makes the request, again when it is safe to, and returns the answer of a success: a body that is JSON, or none
// for a 204.
func (s server) send(ctx context.Context, c call) (response, error) {
	var tries retries
	renewed := false
	for {
		res, reached, err := s.authorized(ctx, c, &renewed)
		// A renewal that failed ends the request with its own failure.
		if _, ok := errors.AsType[*failure](err); ok {
			return response{}, err
		}
		if wait, notice, again := tries.next(c.method, res, err); again && !s.noRetry {
			_, _ = fmt.Fprintln(s.notices, notice)
			// An interrupt ends the process here: the client catches no signal.
			time.Sleep(wait)
			continue
		}
		switch {
		case err != nil:
			return response{}, unanswered(s, c, reached, err)
		case res.status < 200 || res.status > 299:
			return response{}, refusal(s, c, res)
		case res.status != http.StatusNoContent && !json.Valid(res.body):
			return response{}, &failure{status: exitFailed, message: fmt.Sprintf(
				"the answer of %s is not JSON (HTTP %d): is it the URL of a ctxflow server?", s.base, res.status)}
		}
		return res, nil
	}
}

// authorized is try with the token of a browser login, which is renewed first when it is about to expire. After a 401
// it is renewed and the request made again, once: that request was not processed, whatever its method.
func (s server) authorized(ctx context.Context, c call, renewed *bool) (response, *progress, error) {
	login := s.credential.session
	if login == nil {
		return s.try(ctx, c)
	}
	token, err := login.token(ctx)
	if err != nil {
		return response{}, nil, err
	}
	s.credential.token = token
	res, reached, err := s.try(ctx, c)
	if *renewed || err != nil || res.status != http.StatusUnauthorized {
		return res, reached, err
	}
	*renewed = true
	if s.credential.token, err = login.renew(ctx, token); err != nil {
		return response{}, nil, err
	}
	return s.try(ctx, c)
}

// try makes the request once. It never follows a redirect, so that the token never reaches another host.
func (s server) try(ctx context.Context, c call) (response, *progress, error) {
	var body io.Reader = http.NoBody
	if c.body != nil {
		body = bytes.NewReader(c.body)
	}
	if s.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.timeout)
		defer cancel()
	}
	reached := &progress{}
	req, err := http.NewRequestWithContext(reached.trace(ctx), c.method, s.url+c.target(), body)
	if err != nil {
		return response{}, reached, fmt.Errorf("build the request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", s.userAgent)
	if c.body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if s.credential.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.credential.token)
	}
	res, err := s.do(req, math.MaxInt64-1)
	return res, reached, err
}

// do sends req and reads its answer, of which limit bytes at most are accepted.
func (s server) do(req *http.Request, limit int64) (response, error) {
	res, err := s.client.Do(req)
	if err != nil {
		if urlErr, ok := errors.AsType[*url.Error](err); ok {
			err = urlErr.Err
		}
		return response{}, err
	}
	defer func() { _ = res.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return response{}, err
	}
	if int64(len(answer)) > limit {
		return response{}, errors.New("the answer is too large")
	}
	return response{status: res.StatusCode, header: res.Header, body: answer}, nil
}

// progress is how far a request got.
type progress struct{ connected, sent atomic.Bool }

func (p *progress) trace(ctx context.Context) context.Context {
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn:      func(httptrace.GotConnInfo) { p.connected.Store(true) },
		WroteRequest: func(info httptrace.WroteRequestInfo) { p.sent.Store(info.Err == nil) },
	})
}
