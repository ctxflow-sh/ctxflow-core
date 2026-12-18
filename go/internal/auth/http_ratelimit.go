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
// minute for the magic link, and the OAuth server routes.
//
// Reading one's own session (`/get-session`) has no rule: it needs the session cookie, guesses nothing, and the app
// calls it on every page, so a shared client address (a whole organization behind one proxy) must not lock it out.
func ruleFor(path string) (rateRule, bool) {
	switch {
	case path == "/get-session":
		return rateRule{}, false
	// The OAuth endpoints, a minute window each.
	case path == "/oauth2/token":
		return rateRule{60 * time.Second, 20}, true
	case path == "/oauth2/authorize", path == "/oauth2/revoke":
		return rateRule{60 * time.Second, 30}, true
	case path == "/oauth2/register":
		return rateRule{60 * time.Second, 5}, true
	case path == "/organization/invite-member":
		return rateRule{60 * time.Second, 10}, true
	case strings.HasPrefix(path, "/sign-in/magic-link"), strings.HasPrefix(path, "/magic-link/verify"):
		return rateRule{60 * time.Second, 5}, true
	case strings.HasPrefix(path, "/sign-in"), strings.HasPrefix(path, "/sign-up"),
		strings.HasPrefix(path, "/change-password"), strings.HasPrefix(path, "/change-email"):
		return rateRule{10 * time.Second, 3}, true
	case path == "/request-password-reset", path == "/send-verification-email":
		return rateRule{60 * time.Second, 3}, true
	}
	return rateRule{10 * time.Second, 100}, true
}

type rateEntry struct {
	count   int
	last    time.Time
	expires time.Time
}

// limiter counts requests per client address and path in memory, like the default store of better-auth.
//
// The store is per process: with N replicas the limits are N times higher, and a restart resets them.
type limiter struct {
	mu        sync.Mutex
	m         map[string]rateEntry
	now       func() time.Time
	nextSweep time.Time
}

const (
	limiterMaxEntries = 100_000
	limiterSweepEvery = time.Minute
	limiterEvictBatch = 64
)

func newLimiter() *limiter { return &limiter{m: map[string]rateEntry{}, now: time.Now} }

// consume counts one request; it returns false and the seconds to wait when the rule is exceeded.
func (l *limiter) consume(key string, r rateRule) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.evict(now)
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

// evict keeps the table bounded without a scan per request: expired entries are swept once a minute,
// and when the table is still full a small batch of entries is dropped to make room.
func (l *limiter) evict(now time.Time) {
	if now.After(l.nextSweep) {
		for k, e := range l.m {
			if now.After(e.expires) {
				delete(l.m, k)
			}
		}
		l.nextSweep = now.Add(limiterSweepEvery)
	}
	for k := range l.m {
		if len(l.m) < limiterMaxEntries {
			return
		}
		delete(l.m, k)
		if n := len(l.m); n < limiterMaxEntries-limiterEvictBatch {
			return
		}
	}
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
