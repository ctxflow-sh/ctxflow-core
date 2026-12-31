package egress

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"sync"
	"time"
)

const tlsHandshakeTimeout = 10 * time.Second

// Client returns an HTTP client for a URL that a user or a third party named: it connects only where allow says, uses a
// connection for one request, follows no redirect, uses no proxy and sets no timeout (the context holds the deadline).
func Client(allow Policy) *http.Client {
	dial := DialContext(allow)
	return &http.Client{
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				conn, err := dial(ctx, network, address)
				if err != nil {
					return nil, err
				}
				return readAfterWrite(conn), nil
			},
			DialTLSContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				conn, err := dialTLS(ctx, dial, network, address)
				if err != nil {
					return nil, err
				}
				return readAfterWrite(conn), nil
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func dialTLS(ctx context.Context, dial func(context.Context, string, string) (net.Conn, error), network, address string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	raw, err := dial(ctx, network, address)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, tlsHandshakeTimeout)
	defer cancel()
	conn := tls.Client(raw, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	if err := conn.HandshakeContext(ctx); err != nil {
		_ = raw.Close()
		return nil, err
	}
	return conn, nil
}

// gatedConn holds back reads until the request is being written. net/http writes to the log what a server sends on a
// connection that waits for no answer, and those bytes may quote a key.
type gatedConn struct {
	net.Conn
	open    func()
	written <-chan struct{}
}

func readAfterWrite(conn net.Conn) net.Conn {
	written := make(chan struct{})
	return &gatedConn{Conn: conn, written: written, open: sync.OnceFunc(func() { close(written) })}
}

// Read implements net.Conn.
func (c *gatedConn) Read(p []byte) (int, error) {
	<-c.written
	return c.Conn.Read(p)
}

// Write implements net.Conn.
func (c *gatedConn) Write(p []byte) (int, error) {
	c.open()
	return c.Conn.Write(p)
}

// Close implements net.Conn.
func (c *gatedConn) Close() error {
	c.open()
	return c.Conn.Close()
}
