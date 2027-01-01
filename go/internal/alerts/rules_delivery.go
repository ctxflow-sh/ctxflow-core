package alerts

import "time"

// The first HTTP status of each class that says what to do with a delivery.
const (
	statusOK              = 200
	statusRedirection     = 300
	statusClientError     = 400
	statusTooManyRequests = 429
	statusServerError     = 500
)

// The states of a delivery, and the events it tells.
const (
	deliveryPending = "pending"
	deliverySent    = "sent"
	deliveryFailed  = "failed"

	eventFiring   = "firing"
	eventRepeat   = "repeat"
	eventResolved = "resolved"
	eventTest     = "test"
)

// Why an attempt did not send, as a delivery keeps it. It never holds what the other side answered. A delivery of a
// deleted resource is closed with a reason that only ctxflow_alert_due_deliveries writes (migration 00027):
// "organization deleted", "project deleted" or "environment deleted".
const (
	reasonTimeout      = "timeout"
	reasonUnreachable  = "connection failed"
	reasonRefused      = "address not allowed"
	reasonRateLimited  = "rate limited"
	reasonServerError  = "server error"
	reasonRejected     = "rejected"
	reasonRedirect     = "redirect not followed"
	reasonNeedsSecret  = "needs new secret"
	reasonMail         = "mail not sent"
	reasonSomeMail     = "some recipients failed"
	reasonNoRecipients = "no recipients"
	reasonDailyLimit   = "daily limit"
	// reasonSuperseded is also written by SupersedeDeliveries.
	reasonSuperseded = "superseded"
	// reasonSending is the reason of a pending delivery while it is sent.
	reasonSending = "sending"
)

// backoff is the wait after each failed attempt; the attempt after the last one is final.
var backoff = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour}

// attempt is what one try to send gave. status is the HTTP status, 0 when there was none; retry says that a later try
// may succeed.
type attempt struct {
	sent, retry bool
	status      int
	reason      string
}

// answered is the attempt that got an HTTP status.
func answered(status int) attempt {
	out := attempt{status: status}
	switch {
	case status >= statusOK && status < statusRedirection:
		out.sent = true
	case status == statusTooManyRequests:
		out.retry, out.reason = true, reasonRateLimited
	case status >= statusServerError:
		out.retry, out.reason = true, reasonServerError
	case status >= statusRedirection && status < statusClientError:
		out.reason = reasonRedirect
	default:
		out.reason = reasonRejected
	}
	return out
}

// settle is where a delivery stands after its attempt number made: sent, failed, or pending until next.
func settle(a attempt, made int, now time.Time) (status string, next time.Time) {
	switch {
	case a.sent:
		return deliverySent, now
	case a.retry && made <= len(backoff):
		return deliveryPending, now.Add(backoff[made-1])
	}
	return deliveryFailed, now
}

// shownStatus is the status of a delivery as the API says it: one closed because a newer event replaced it is not a
// failure.
func shownStatus(status, reason string) string {
	if status == deliveryFailed && reason == reasonSuperseded {
		return reasonSuperseded
	}
	return status
}
