// Package egress guards the connections to addresses that a user or a third party named, so that they cannot reach the
// local network. An address is checked after the name is resolved, and the connection goes to the checked address, so a
// name that changes its answer between the check and the connection gains nothing.
package egress

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"time"
)

// ErrRefused is the failure for a host that is, or resolves to, an address the policy does not allow.
var ErrRefused = errors.New("the address is not allowed")

// Policy reports whether a connection to addr is allowed.
type Policy func(addr netip.Addr) bool

// PublicAddr reports whether addr is a public, routable address: none of the loopback, private, link-local,
// shared, documentation, benchmarking, multicast or reserved ranges.
func PublicAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() || addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	return !contains(nonPublic, addr)
}

// PublicEndpointAddr is the policy of an endpoint that a user names: PublicAddr, without the platform services and the
// address forms that PublicAddr lets through.
func PublicEndpointAddr(addr netip.Addr) bool {
	return endpointForm(addr) && PublicAddr(addr)
}

// PublicOrPrivateAddr also allows the loopback, private and shared ranges, for a service that the operator runs next to
// this one. Link-local addresses and the platform services of cloud providers stay refused.
func PublicOrPrivateAddr(addr netip.Addr) bool {
	if !endpointForm(addr) {
		return false
	}
	addr = addr.Unmap()
	return PublicAddr(addr) || addr.IsLoopback() || addr.IsPrivate() || shared.Contains(addr)
}

// endpointForm refuses what no endpoint may be: an address with a zone, a platform service, and the IPv6 ranges that
// carry an IPv4 address or are only local to a site (the loopback address aside).
func endpointForm(addr netip.Addr) bool {
	if addr.Zone() != "" {
		return false
	}
	addr = addr.Unmap()
	if slices.Contains(metadata, addr) {
		return false
	}
	return addr.IsLoopback() || !contains(embeddedOrSiteLocal, addr)
}

var embeddedOrSiteLocal = []netip.Prefix{
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("fec0::/10"),
}

// shared is the carrier-grade NAT range, which overlay networks also use.
var shared = netip.MustParsePrefix("100.64.0.0/10")

// metadata are the cloud metadata and platform services, whether or not their range is refused anyway.
var metadata = []netip.Addr{
	netip.MustParseAddr("169.254.169.254"),
	netip.MustParseAddr("100.100.100.200"),
	netip.MustParseAddr("168.63.129.16"),
	netip.MustParseAddr("fd00:ec2::254"),
	netip.MustParseAddr("fd20:ce::254"),
}

var nonPublic = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24",
		"203.0.113.0/24", "240.0.0.0/4", "255.255.255.255/32", "64:ff9b::/96", "100::/64", "2001:db8::/32", "2001::/23", "2002::/16", "fec0::/10",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

func contains(prefixes []netip.Prefix, addr netip.Addr) bool {
	return slices.ContainsFunc(prefixes, func(p netip.Prefix) bool { return p.Contains(addr) })
}

// Resolve resolves host once and returns its addresses. The host is refused (ErrRefused) when any of them is not
// allowed.
func Resolve(ctx context.Context, host string, allow Policy) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		if !allow(ip) {
			return nil, ErrRefused
		}
		return []netip.Addr{ip}, nil
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("the host does not resolve: %w", err)
	}
	if len(addrs) == 0 {
		return nil, errors.New("the host does not resolve")
	}
	for _, a := range addrs {
		if !allow(a) {
			return nil, ErrRefused
		}
	}
	return addrs, nil
}

// dialTimeout limits the lookup of a name, and the connection to each of its addresses.
const dialTimeout = 10 * time.Second

// DialContext returns a dial function for an http.Transport that resolves and checks the host of every new connection
// and connects to a checked address.
func DialContext(allow Policy) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		lookup, cancel := context.WithTimeout(ctx, dialTimeout)
		defer cancel()
		addrs, err := Resolve(lookup, host, allow)
		if err != nil {
			return nil, err
		}
		dialer := net.Dialer{Timeout: dialTimeout}
		var failures []error
		for _, a := range addrs {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(a.String(), port))
			if err == nil {
				return conn, nil
			}
			failures = append(failures, err)
		}
		return nil, errors.Join(failures...)
	}
}
