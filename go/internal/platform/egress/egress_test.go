package egress_test

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/egress"
)

// refusedAlways are loopback-free addresses that no policy allows: link-local and cloud metadata, also in IPv6 forms.
var refusedAlways = []string{
	"169.254.169.254", // metadata of most clouds
	"169.254.170.2",   // metadata of ECS tasks
	"169.254.0.1",
	"100.100.100.200", // metadata of Alibaba Cloud
	"192.0.0.192",     // metadata of Oracle Cloud
	"fe80::1",
	"fe80::1%lo",
	"fd00:ec2::254", // metadata of AWS over IPv6
	"fd20:ce::254",  // metadata of Google Cloud over IPv6
	"::ffff:169.254.169.254",
	"::ffff:100.100.100.200",
	"64:ff9b::a9fe:a9fe", // 169.254.169.254 behind NAT64
}

// privateRanges are loopback, private and shared addresses: not public, allowed with the operator setting.
var privateRanges = []string{
	"127.0.0.1", "127.255.255.254", "::1", "::ffff:127.0.0.1",
	"10.0.0.1", "10.255.255.255", "172.16.0.1", "172.31.255.254", "192.168.0.1", "::ffff:10.0.0.1",
	"::ffff:192.168.0.1", "100.64.0.1", "100.127.255.254", "fc00::1", "fd12:3456:789a::1",
}

// AC1: only public addresses are public.
func TestPublicAddr(t *testing.T) {
	notPublic := slices.Concat(refusedAlways, privateRanges, []string{
		"0.0.0.0", "::", "::ffff:0.0.0.0", "224.0.0.1", "ff02::1", "255.255.255.255",
		"64:ff9b::7f00:1", "64:ff9b::a00:1", "2002:7f00:1::", "2002:a9fe:a9fe::",
	})
	for _, s := range notPublic {
		if egress.PublicAddr(netip.MustParseAddr(s)) {
			t.Errorf("PublicAddr(%s) = true, want false", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "1.1.1.1", "172.32.0.1", "100.128.0.1", "2606:4700:4700::1111", "::ffff:8.8.8.8"} {
		if !egress.PublicAddr(netip.MustParseAddr(s)) {
			t.Errorf("PublicAddr(%s) = false, want true", s)
		}
	}
	if egress.PublicAddr(netip.Addr{}) {
		t.Error("PublicAddr(zero address) = true, want false")
	}
}

// AC2: the operator setting allows private addresses, never link-local or metadata ones.
func TestPublicOrPrivateAddr(t *testing.T) {
	for _, s := range slices.Concat(privateRanges, []string{"8.8.8.8", "2606:4700:4700::1111"}) {
		if !egress.PublicOrPrivateAddr(netip.MustParseAddr(s)) {
			t.Errorf("PublicOrPrivateAddr(%s) = false, want true", s)
		}
	}
	for _, s := range refusedAlways {
		if egress.PublicOrPrivateAddr(netip.MustParseAddr(s)) {
			t.Errorf("PublicOrPrivateAddr(%s) = true, want false", s)
		}
	}
}

// AC1: a refused literal address or local name fails with ErrRefused.
func TestResolveRefuses(t *testing.T) {
	hosts := slices.Concat(refusedAlways, privateRanges, []string{"localhost", "0.0.0.0", "::"})
	for _, host := range hosts {
		// A zone is only meaningful to the dialer; any failure keeps the address out.
		if _, err := egress.Resolve(t.Context(), host, egress.PublicAddr); !errors.Is(err, egress.ErrRefused) {
			t.Errorf("Resolve(%q) error = %v, want ErrRefused", host, err)
		}
	}
}

// listener counts the connections that reach one local address.
type listener struct {
	port     string
	accepted atomic.Int32
}

func listen(t *testing.T, address string) *listener {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", address)
	if err != nil {
		t.Skipf("cannot listen on %s: %v", address, err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	l := &listener{port: port}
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

// none fails when a connection reached the listener, after giving a late accept the time to be counted.
func (l *listener) none(t *testing.T) {
	t.Helper()
	time.Sleep(50 * time.Millisecond)
	if n := l.accepted.Load(); n != 0 {
		t.Errorf("the refused address got %d connections, want 0", n)
	}
}

func dial(t *testing.T, allow egress.Policy, host, port string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	conn, err := egress.DialContext(allow)(ctx, "tcp", net.JoinHostPort(host, port))
	if err == nil {
		_ = conn.Close()
	}
	return err
}

// AC1: the dialer opens no connection to a refused address.
func TestDialContextRefuses(t *testing.T) {
	v4 := listen(t, "127.0.0.1:0")
	for _, host := range []string{"127.0.0.1", "::ffff:127.0.0.1", "localhost", "0.0.0.0"} {
		if err := dial(t, egress.PublicAddr, host, v4.port); !errors.Is(err, egress.ErrRefused) {
			t.Errorf("dial %q error = %v, want ErrRefused", host, err)
		}
	}
	v4.none(t)

	t.Run("IPv6", func(t *testing.T) {
		v6 := listen(t, "[::1]:0")
		for _, host := range []string{"::1", "::"} {
			if err := dial(t, egress.PublicAddr, host, v6.port); !errors.Is(err, egress.ErrRefused) {
				t.Errorf("dial %q error = %v, want ErrRefused", host, err)
			}
		}
		v6.none(t)
	})

	// AC2: still refused with the operator setting.
	for _, host := range refusedAlways {
		if err := dial(t, egress.PublicOrPrivateAddr, host, "80"); !errors.Is(err, egress.ErrRefused) {
			t.Errorf("dial %q with private addresses allowed: error = %v, want ErrRefused", host, err)
		}
	}
}

// only is a test policy: one loopback address stands for "allowed", every other one for "refused".
func only(allowed string) egress.Policy {
	want := netip.MustParseAddr(allowed)
	return func(addr netip.Addr) bool { return addr.Unmap() == want }
}

// pair listens on the same port of the allowed and of the refused test address.
func pair(t *testing.T) (allowed, refused *listener) {
	t.Helper()
	allowed = listen(t, "127.0.0.1:0")
	return allowed, listen(t, "127.0.0.2:"+allowed.port)
}

// AC1: the address of a redirect target is checked too.
func TestDialContextChecksARedirect(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refused := listen(t, "127.0.0.2:0")
	srv := &http.Server{
		Handler:           http.RedirectHandler("http://127.0.0.2:"+refused.port+"/", http.StatusTemporaryRedirect),
		ReadHeaderTimeout: time.Second,
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	client := &http.Client{Transport: &http.Transport{DialContext: egress.DialContext(only("127.0.0.1"))}}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ln.Addr().String()+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Do(req)
	if err == nil {
		_ = res.Body.Close()
	}
	if !errors.Is(err, egress.ErrRefused) {
		t.Errorf("error = %v, want ErrRefused", err)
	}
	refused.none(t)
}

// fakeDNS replaces the default resolver: the n-th IPv4 query gets answers[n], the last one from then on. It returns
// the number of IPv4 queries served.
func fakeDNS(t *testing.T, answers ...[]string) *atomic.Int32 {
	t.Helper()
	var (
		queries atomic.Int32
		mu      sync.Mutex
	)
	previous := net.DefaultResolver
	t.Cleanup(func() { net.DefaultResolver = previous })
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(context.Context, string, string) (net.Conn, error) {
			client, server := net.Pipe()
			go serveDNS(server, func() []string {
				mu.Lock()
				defer mu.Unlock()
				n := int(queries.Add(1)) - 1
				return answers[min(n, len(answers)-1)]
			})
			return client, nil
		},
	}
	return &queries
}

// serveDNS answers the queries of one stream connection (RFC 1035, 4.2.2); only A queries get records.
func serveDNS(conn net.Conn, next func() []string) {
	defer func() { _ = conn.Close() }()
	for {
		var size uint16
		if binary.Read(conn, binary.BigEndian, &size) != nil {
			return
		}
		query := make([]byte, size)
		if _, err := io.ReadFull(conn, query); err != nil {
			return
		}
		reply := answer(query, next)
		var replyLength uint16
		for range reply {
			replyLength++ // a reply of a few records
		}
		length := binary.BigEndian.AppendUint16(nil, replyLength)
		if _, err := conn.Write(append(length, reply...)); err != nil {
			return
		}
	}
}

// answer builds the reply to one query with one question.
func answer(query []byte, next func() []string) []byte {
	end := 12
	for query[end] != 0 {
		end += int(query[end]) + 1
	}
	end += 5 // the root label, the type and the class
	var ips []string
	if binary.BigEndian.Uint16(query[end-4:]) == 1 {
		ips = next()
	}
	reply := slices.Clone(query[:end])
	copy(reply[2:12], []byte{0x81, 0x80, 0, 1, 0, 0, 0, 0, 0, 0})
	for _, ip := range ips {
		reply[7]++ // the count of answers
		a := netip.MustParseAddr(ip).As4()
		reply = append(reply, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 0, 0, 4)
		reply = append(reply, a[:]...)
	}
	return reply
}

// AC1: a name with one refused address among allowed ones is refused.
func TestResolveRefusesAMixedName(t *testing.T) {
	queries := fakeDNS(t, []string{"8.8.8.8", "10.0.0.1"})
	_, err := egress.Resolve(t.Context(), "mixed.example.test", egress.PublicAddr)
	if queries.Load() == 0 {
		t.Fatal("the fake DNS got no query")
	}
	if !errors.Is(err, egress.ErrRefused) {
		t.Errorf("error = %v, want ErrRefused", err)
	}
}

// AC1: a name that changes its answer between the check and the connection gains nothing.
func TestDialContextDNSRebinding(t *testing.T) {
	allowed, refused := pair(t)
	queries := fakeDNS(t, []string{"127.0.0.1"}, []string{"127.0.0.2"})
	port := allowed.port

	first := dial(t, only("127.0.0.1"), "rebind.example.test", port)
	if queries.Load() == 0 {
		t.Fatal("the fake DNS got no query")
	}
	if first != nil && !errors.Is(first, egress.ErrRefused) {
		t.Errorf("first dial error = %v, want nil or ErrRefused", first)
	}
	refused.none(t)

	if err := dial(t, only("127.0.0.1"), "rebind.example.test", port); !errors.Is(err, egress.ErrRefused) {
		t.Errorf("dial after the name changed: error = %v, want ErrRefused", err)
	}
	refused.none(t)
}
