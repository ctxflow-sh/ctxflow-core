package cli

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"
)

const (
	// maxWaits is how often a request waits because the server asks to, and longestWait the longest it accepts to.
	maxWaits    = 3
	longestWait = 60
)

// backoff is the wait before each further try of a request the server could not answer.
var backoff = []time.Duration{time.Second, 2 * time.Second}

// retries counts the further tries of one request.
type retries struct{ waits, failures int }

// next says whether the request is tried again after this answer or error, after what wait and with what notice.
func (r *retries) next(method string, res response, err error) (time.Duration, string, bool) {
	// A 429 says that the request was not processed, so any method can be sent again.
	if err == nil && res.status == http.StatusTooManyRequests {
		seconds, ok := retryAfter(res.header)
		if !ok || seconds > longestWait || r.waits == maxWaits {
			return 0, "", false
		}
		r.waits++
		seconds = max(seconds, 1) // never at once, also when the date has passed
		return time.Duration(seconds) * time.Second,
			fmt.Sprintf("Too many requests: trying again in %d s (%d of %d).", seconds, r.waits, maxWaits), true
	}
	// A request that changes something may have been processed: only a read is safe to repeat.
	if method != http.MethodGet || r.failures == len(backoff) || !passing(res, err) {
		return 0, "", false
	}
	seconds, _ := retryAfter(res.header)
	if seconds > longestWait {
		return 0, "", false
	}
	reason := "No complete answer"
	if err == nil {
		reason = fmt.Sprintf("The server is not available (HTTP %d)", res.status)
	}
	wait := max(backoff[r.failures], time.Duration(seconds)*time.Second)
	r.failures++
	return wait, fmt.Sprintf("%s: trying again in %s (%d of %d).", reason, wait, r.failures, len(backoff)), true
}

// passing is true for a failure that may be gone at the next try. A time limit is not one: the next try would likely
// take as long.
func passing(res response, err error) bool {
	if err != nil {
		return !errors.Is(err, context.DeadlineExceeded)
	}
	switch res.status {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		code := readEnvelope(res.body).Code
		return code == "" || code == "UNAVAILABLE"
	}
	return false
}

// retryAfter is the number of seconds the server asks to wait, given as such or as the date to wait for. A date is
// counted from the Date of the same answer when it has one: the clock of this machine may be wrong.
func retryAfter(header http.Header) (int, bool) {
	value := header.Get("Retry-After")
	if seconds, err := strconv.Atoi(value); err == nil {
		return seconds, seconds >= 0
	}
	date, err := http.ParseTime(value)
	if err != nil {
		return 0, false
	}
	now, err := http.ParseTime(header.Get("Date"))
	if err != nil {
		now = time.Now()
	}
	return int(math.Ceil(max(date.Sub(now), 0).Seconds())), true
}
