package egress

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

const (
	// postTimeout limits a whole call of Post.
	postTimeout = 10 * time.Second
	// postResponseLimit is the most Post reads of an answer.
	postResponseLimit = 4 << 10
)

// The failures of a call that got no answer; ErrRefused is the third one.
var (
	ErrTimeout     = errors.New("the call timed out")
	ErrUnreachable = errors.New("the server could not be reached")
)

// Post sends body to an address that a user named and returns the status of the answer, whose body is discarded. It
// follows no redirect. The error is ErrRefused, ErrTimeout or ErrUnreachable, and never quotes the URL.
func Post(ctx context.Context, allow Policy, target string, header map[string]string, body []byte) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, postTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return 0, ErrUnreachable
	}
	for name, value := range header {
		req.Header.Set(name, value)
	}
	res, err := Client(allow).Do(req)
	if err != nil {
		return 0, failureOf(err)
	}
	defer func() { _ = res.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, postResponseLimit)) // the status is the answer
	return res.StatusCode, nil
}

func failureOf(err error) error {
	var timeout net.Error
	switch {
	case errors.Is(err, ErrRefused):
		return ErrRefused
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return ErrTimeout
	}
	return ErrUnreachable
}

// CheckURL fails unless target is an absolute https URL (or http with allowHTTP) with no user or fragment, whose host
// resolves to addresses that allow takes: ErrRefused for another address. It looks the name up; the address is checked
// again on every connection.
func CheckURL(ctx context.Context, allow Policy, target string, allowHTTP bool) error {
	u, err := url.Parse(target)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" ||
		(u.Scheme != "https" && (u.Scheme != "http" || !allowHTTP)) {
		return errors.New("not an absolute https URL")
	}
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	_, err = Resolve(ctx, u.Hostname(), allow)
	return err
}
