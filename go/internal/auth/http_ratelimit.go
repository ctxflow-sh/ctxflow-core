package auth

import (
	"math"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// rateRule is a window of seconds and the requests it allows.
type rateRule struct {
	window time.Duration
	max    int
}

// ruleFor is the rate rule of an /api/auth path (relative to /api/auth), as better-auth sets it: ten
// seconds and 100 requests, three for the sign-in, sign-up and password change routes, five a
// minute for the magic link.
func ruleFor(path string) rateRule {
	switch {
	case strings.HasPrefix(path, "/sign-in/magic-link"), strings.HasPrefix(path, "/magic-link/verify"):
		return rateRule{60 * time.Second, 5}
	case strings.HasPrefix(path, "/sign-in"), strings.HasPrefix(path, "/sign-up"),
		strings.HasPrefix(path, "/change-password"), strings.HasPrefix(path, "/change-email"):
		return rateRule{10 * time.Second, 3}
	case path == "/request-password-reset", path == "/send-verification-email":
		return rateRule{60 * time.Second, 3}
	}
	return rateRule{10 * time.Second, 100}
}

type rateEntry struct {
	count   int
	last    time.Time
	expires time.Time
}

// limiter counts requests per client address and path in memory, like the default store of better-auth.
type limiter struct {
	mu  sync.Mutex
	m   map[string]rateEntry
	now func() time.Time
}

const limiterMaxEntries = 100_000

func newLimiter() *limiter { return &limiter{m: map[string]rateEntry{}, now: time.Now} }

// consume counts one request; it returns false and the seconds to wait when the rule is exceeded.
func (l *limiter) consume(key string, r rateRule) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.m) > limiterMaxEntries {
		for k, e := range l.m {
			if now.After(e.expires) {
				delete(l.m, k)
			}
		}
	}
	e, ok := l.m[key]
	if !ok || now.After(e.expires) || now.Sub(e.last) >= r.window {
		l.m[key] = rateEntry{count: 1, last: now, expires: now.Add(r.window)}
		return true, 0
	}
	if e.count >= r.max {
		return false, int(math.Ceil(e.last.Add(r.window).Sub(now).Seconds()))
	}
	l.m[key] = rateEntry{count: e.count + 1, last: now, expires: now.Add(r.window)}
	return true, 0
}

// ClientIP is the address of the client: the first value of the trusted header (set by your reverse
// proxy, which must replace client values), else the socket address.
func ClientIP(r *http.Request, trustedHeader string) string {
	if trustedHeader != "" {
		if v, _, _ := strings.Cut(r.Header.Get(trustedHeader), ","); strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
