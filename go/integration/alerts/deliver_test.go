//go:build integration

package alerts

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	deliverKind    = "alerts.deliver"
	slackOriginEnv = "CTXFLOW_TEST_SLACK_ORIGIN"
	// receiverNote is the body the receiver answers with: it must never be stored or shown.
	receiverNote = "receiver-private-note"
)

// hit is one request the receiver got.
type hit struct {
	method string
	header http.Header
	body   []byte
}

// receiver is a loopback stand-in for Slack and for a webhook endpoint. Each path answers 200 until told otherwise.
type receiver struct {
	*httptest.Server
	mu     sync.Mutex
	hits   map[string][]hit
	status map[string]int
}

func newReceiver(t *testing.T) *receiver {
	t.Helper()
	r := &receiver{hits: map[string][]hit{}, status: map[string]int{}}
	r.Server = httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(r.Close)
	return r
}

func (r *receiver) serve(w http.ResponseWriter, req *http.Request) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hits[req.URL.Path] = append(r.hits[req.URL.Path], hit{method: req.Method, header: req.Header.Clone(), body: body})
	if status := r.status[req.URL.Path]; status != 0 {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, receiverNote)
	}
}

func (r *receiver) answer(path string, status int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status[path] = status
}

func (r *receiver) got(path string) []hit {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.hits[path])
}

// newFixtureWith is newFixture with a server configured by opts.
func newFixtureWith(t *testing.T, label string, opts ...harness.ServerOption) *fixture {
	t.Helper()
	tenant := harness.SeedTenant(t, label)
	as := func(role harness.Role) harness.Credential {
		return harness.Credential{Cookie: harness.SeedMember(t, tenant, harness.MemberOpts{Role: role}).Cookie}
	}
	return &fixture{s: newServer(t, opts...), tenant: tenant, owner: as(harness.RoleOwner), viewer: as(harness.RoleViewer)}
}

// ruleTo creates the latency rule "Slow turns" with the channels and checks they are linked.
func (f *fixture) ruleTo(t *testing.T, channelIDs ...string) string {
	t.Helper()
	body := latencyRule(f.tenant.EnvironmentID, "Slow turns")
	body["channelIds"] = channelIDs
	id := f.create(t, body).ID
	linked := harness.Rows[string](t, `select channel_id from alert_rule_channel where rule_id = $1`, id)
	harness.Equal(t, "linked channels", slices.Sorted(slices.Values(linked)), slices.Sorted(slices.Values(channelIDs)))
	return id
}

func (f *fixture) fire(t *testing.T, ruleID string) {
	t.Helper()
	f.turns(t, 3, slow)
	harness.Equal(t, "state", f.evaluate(t, ruleID).State, "firing")
}

// resolve takes the rule back to ok: two clean evaluations.
func (f *fixture) resolve(t *testing.T, ruleID string) {
	t.Helper()
	f.leaveWindow(t)
	f.turns(t, 3, fast)
	f.evaluate(t, ruleID)
	harness.Equal(t, "state", f.evaluate(t, ruleID).State, "ok")
}

func (f *fixture) deliver(t *testing.T) {
	t.Helper()
	got := harness.RunInstanceKind(t, f.s, deliverKind)
	harness.Equal(t, "kind, status, error", [3]string{got.Kind, got.Status, got.Error}, [3]string{deliverKind, "succeeded", ""})
}

// deliveryRow is what the database holds of a delivery.
type deliveryRow struct {
	ID          string     `db:"id"`
	EpisodeID   *string    `db:"episode_id"`
	Event       string     `db:"event"`
	Status      string     `db:"status"`
	Attempts    int        `db:"attempts"`
	NextAttempt time.Time  `db:"next_attempt_at"`
	LastStatus  *int       `db:"last_status"`
	LastReason  string     `db:"last_reason"`
	SentAt      *time.Time `db:"sent_at"`
}

// deliveries are the deliveries of a channel, the oldest first.
func deliveries(t *testing.T, channelID string) []deliveryRow {
	t.Helper()
	return harness.Rows[deliveryRow](t, `select id, episode_id, event, status, attempts, next_attempt_at, last_status,
		last_reason, sent_at from alert_delivery where channel_id = $1 order by created_at, id`, channelID)
}

type lastDelivery struct {
	Event      string    `json:"event"`
	Status     string    `json:"status"`
	At         time.Time `json:"at"`
	HTTPStatus *int      `json:"httpStatus"`
	Reason     string    `json:"reason"`
}

func (f *fixture) lastDelivery(t *testing.T, channelID string) lastDelivery {
	t.Helper()
	got := harness.OK[struct {
		LastDelivery *lastDelivery `json:"lastDelivery"`
	}](t, harness.Get(t, f.s, f.viewer, channelPath(f.tenant.ProjectID, channelID)))
	return harness.Deref(t, got.LastDelivery, "lastDelivery")
}

// assertSent checks the newest delivery of a channel, sent at the first attempt, in the database and in the API.
func (f *fixture) assertSent(t *testing.T, channelID, event string, count int) deliveryRow {
	t.Helper()
	rows := deliveries(t, channelID)
	harness.Equal(t, "deliveries", len(rows), count)
	row := rows[len(rows)-1]
	harness.Equal(t, "event, status, attempts", [3]any{row.Event, row.Status, row.Attempts}, [3]any{event, "sent", 1})
	harness.Deref(t, row.SentAt, "sent_at")
	harness.Deref(t, row.EpisodeID, "episode_id")
	last := f.lastDelivery(t, channelID)
	harness.Equal(t, "lastDelivery event, status", [2]string{last.Event, last.Status}, [2]string{event, "sent"})
	return row
}

func (f *fixture) assertPending(t *testing.T, channelID, event string) {
	t.Helper()
	rows := deliveries(t, channelID)
	row := rows[len(rows)-1]
	harness.Equal(t, "event, status, attempts", [3]any{row.Event, row.Status, row.Attempts}, [3]any{event, "pending", 0})
	harness.Equal(t, "episode", harness.Deref(t, row.EpisodeID, "episode_id"),
		harness.One[string](t, `select e.id from alert_episode e join alert_rule_channel rc on rc.rule_id = e.rule_id
			where rc.channel_id = $1 order by e.started_at desc limit 1`, channelID))
}

// Deliveries: alerts.evaluate writes one pending row per channel of the rule and alerts.deliver sends it. Email
// message: the subjects, and a link to the alert in the app.
func TestEmailDelivery(t *testing.T) {
	f := newFixture(t, "alert-email")
	to := harness.SeedMember(t, f.tenant, harness.MemberOpts{Role: harness.RoleMember})
	channel := f.createChannel(t, map[string]any{"name": "on call", "type": "email", "recipients": []string{to.UserID}})
	id := f.ruleTo(t, channel.ID)
	const firing, resolved = "[ctxflow] Alert firing: Slow turns", "[ctxflow] Alert resolved: Slow turns"

	f.fire(t, id)
	f.assertPending(t, channel.ID, "firing")
	harness.Equal(t, "mails before the delivery run", f.s.LoggedMailCount(to.Email, "[ctxflow]"), 0)
	f.deliver(t)
	f.assertMailLink(t, to.Email, firing, id)
	f.assertSent(t, channel.ID, "firing", 1)
	f.deliver(t)
	harness.Equal(t, "firing mails", f.s.LoggedMailCount(to.Email, firing), 1)

	f.resolve(t, id)
	f.assertPending(t, channel.ID, "resolved")
	f.deliver(t)
	f.assertMailLink(t, to.Email, resolved, id)
	f.assertSent(t, channel.ID, "resolved", 2)
	harness.Equal(t, "firing, resolved mails",
		[2]int{f.s.LoggedMailCount(to.Email, firing), f.s.LoggedMailCount(to.Email, resolved)}, [2]int{1, 1})
}

// alertLink is the link to the alert in the app, which every channel message of a rule carries.
func (f *fixture) alertLink(ruleID string) string {
	return f.s.BaseURL + "/projects/" + f.tenant.ProjectID + "/alerts?rule=" + ruleID +
		"&environment=" + f.tenant.EnvironmentID
}

// assertMailLink waits for the mail and checks that its link is the alert.
func (f *fixture) assertMailLink(t *testing.T, email, subject, ruleID string) {
	t.Helper()
	link := f.s.LoggedLinks(t, email, subject, 1)[0]
	harness.Equal(t, "the link of the mail", link, f.alertLink(ruleID))
}

// webhookBody is the "Webhook message" of the contract.
type webhookBody struct {
	Type         string         `json:"type"`
	ID           string         `json:"id"`
	OccurredAt   time.Time      `json:"occurredAt"`
	Alert        map[string]any `json:"alert"`
	Organization struct {
		ID string `json:"id"`
	} `json:"organization"`
	Project     struct{ ID, Name string } `json:"project"`
	Environment struct{ ID, Name string } `json:"environment"`
	URL         string                    `json:"url"`
}

var webhookKeys = []string{"alert", "environment", "id", "occurredAt", "organization", "project", "type", "url"}

var webhookAlertKeys = []string{
	"comparator", "episodeId", "metric", "name", "resolvedAt", "ruleId", "severity", "startedAt",
	"stat", "threshold", "unit", "value", "window",
}

// assertSigningSecret: "whsec_ + base64 of 32 random bytes". It returns the key.
func assertSigningSecret(t *testing.T, secret string) []byte {
	t.Helper()
	encoded, ok := strings.CutPrefix(secret, "whsec_")
	key, err := base64.StdEncoding.DecodeString(encoded)
	if !ok || err != nil || len(key) != 32 {
		t.Fatalf("signing secret: want whsec_ and base64 of 32 bytes, got %d bytes (%v)", len(key), err)
	}
	return key
}

// assertSignature verifies a request as Standard Webhooks: v1,base64(HMAC-SHA256(key, "{id}.{timestamp}.{body}")).
func assertSignature(t *testing.T, h hit, secret, deliveryID string) {
	t.Helper()
	id, at := h.header.Get("webhook-id"), h.header.Get("webhook-timestamp")
	harness.Equal(t, "webhook-id", id, deliveryID)
	unix, err := strconv.ParseInt(at, 10, 64)
	if err != nil || time.Since(time.Unix(unix, 0)).Abs() > time.Minute {
		t.Errorf("webhook-timestamp %q is not the unix time of now", at)
	}
	mac := hmac.New(sha256.New, assertSigningSecret(t, secret))
	mac.Write([]byte(id + "." + at + "."))
	mac.Write(h.body)
	harness.Equal(t, "webhook-signature", h.header.Get("webhook-signature"),
		"v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
}

// channelSuite follows one rule that sends to a Slack and to a webhook channel.
type channelSuite struct {
	*fixture
	receiver         *receiver
	slack, webhook   string
	secret, ruleID   string
	slackPath, label string
}

// The test origin replaces https://hooks.slack.com in the check too, so the Slack URL is one of the receiver.
//
// Webhook message: the body, and the Standard Webhooks signature made with the signingSecret of create. Slack message:
// text and blocks with the rule name, state, value and a link.
func TestSlackAndWebhookDelivery(t *testing.T) {
	r := newReceiver(t)
	f := newFixtureWith(t, "alert-hooks", harness.WithEnv(privateEnv, "1"), harness.WithEnv(slackOriginEnv, r.URL))
	s := &channelSuite{fixture: f, receiver: r, label: "alert-hooks", slackPath: "/services/T0000/B0000/stubslack"}
	s.slack = f.createChannel(t, map[string]any{"name": "slack", "type": "slack", "url": r.URL + s.slackPath}).ID
	hook := f.createChannel(t, map[string]any{"name": "hook", "type": "webhook", "url": r.URL + "/hook"})
	s.webhook, s.secret = hook.ID, hook.SigningSecret
	s.ruleID = f.ruleTo(t, s.slack, s.webhook)
	for _, step := range []struct {
		name string
		step func(*testing.T)
	}{{"firing", s.firing}, {"resolved", s.resolved}} {
		if !t.Run(step.name, step.step) {
			t.FailNow()
		}
	}
}

func (s *channelSuite) firing(t *testing.T) {
	s.fire(t, s.ruleID)
	s.assertPending(t, s.slack, "firing")
	s.assertPending(t, s.webhook, "firing")
	harness.Equal(t, "requests before the delivery run", len(s.receiver.got("/hook"))+len(s.receiver.got(s.slackPath)), 0)
	s.deliver(t)
	body := s.assertWebhook(t, "firing", 1)
	harness.Equal(t, "resolvedAt", body.Alert["resolvedAt"], nil)
	s.assertSlack(t, "firing", 1)
	s.deliver(t)
	harness.Equal(t, "nothing is sent twice", [2]int{len(s.receiver.got("/hook")), len(s.receiver.got(s.slackPath))}, [2]int{1, 1})
}

func (s *channelSuite) resolved(t *testing.T) {
	s.resolve(t, s.ruleID)
	s.deliver(t)
	body := s.assertWebhook(t, "resolved", 2)
	if body.Alert["resolvedAt"] == nil {
		t.Error("alert.resolvedAt is null in a resolved message")
	}
	s.assertSlack(t, "resolved", 2)
}

// assertWebhook checks the n-th webhook request, the one of event.
func (s *channelSuite) assertWebhook(t *testing.T, event string, n int) webhookBody {
	t.Helper()
	row := s.assertSent(t, s.webhook, event, n)
	hits := s.receiver.got("/hook")
	harness.Equal(t, "webhook requests", len(hits), n)
	h := hits[n-1]
	harness.Equal(t, "method", h.method, http.MethodPost)
	harness.Equal(t, "content type is JSON", strings.HasPrefix(h.header.Get("Content-Type"), "application/json"), true)
	assertSignature(t, h, s.secret, row.ID)
	var keys map[string]any
	var body webhookBody
	harness.DecodeJSON(t, string(h.body), &keys)
	harness.DecodeJSON(t, string(h.body), &body)
	harness.Equal(t, "fields", slices.Sorted(maps.Keys(keys)), webhookKeys)
	harness.Equal(t, "fields of alert", slices.Sorted(maps.Keys(body.Alert)), webhookAlertKeys)
	s.assertWebhookValues(t, body, event, row)
	s.assertNoTraceData(t, h.body)
	return body
}

func (s *channelSuite) assertWebhookValues(t *testing.T, body webhookBody, event string, row deliveryRow) {
	t.Helper()
	harness.Equal(t, "type", body.Type, "alert."+event)
	// "id is the delivery id (= webhook-id)": the signature check ties webhook-id to the same row.
	harness.Equal(t, "id", body.ID, row.ID)
	if time.Since(body.OccurredAt).Abs() > 10*time.Minute {
		t.Errorf("occurredAt %s: want a recent time", body.OccurredAt)
	}
	a := body.Alert
	harness.Equal(t, "rule", [6]any{a["ruleId"], a["name"], a["metric"], a["stat"], a["comparator"], a["severity"]},
		[6]any{s.ruleID, "Slow turns", "turns.latency", "p95", ">", "critical"})
	value := float64(slow)
	if event == "resolved" {
		value = fast
	}
	harness.Equal(t, "threshold, unit, value", [3]any{a["threshold"], a["unit"], a["value"]},
		[3]any{float64(threshold), "ms", value})
	harness.Equal(t, "episodeId", a["episodeId"], any(harness.Deref(t, row.EpisodeID, "episode_id")))
	harness.Equal(t, "window", a["window"], any("5m"))
	if a["startedAt"] == nil {
		t.Error("alert.startedAt is null")
	}
	harness.Equal(t, "organization, project, environment",
		[5]string{body.Organization.ID, body.Project.ID, body.Project.Name, body.Environment.ID, body.Environment.Name},
		[5]string{s.tenant.TenantID, s.tenant.ProjectID, s.label, s.tenant.EnvironmentID, "prod"})
	harness.Equal(t, "url is the link to the alert", body.URL, s.alertLink(s.ruleID))
}

// assertNoTraceData: "never end-user data, span text or trace ids".
func (s *channelSuite) assertNoTraceData(t *testing.T, body []byte) {
	t.Helper()
	traces := harness.Rows[string](t, `select distinct trace_id from span where environment_id = $1`, s.tenant.EnvironmentID)
	if len(traces) == 0 {
		t.Fatal("no trace id to look for")
	}
	assertNoneOf(t, "message", string(body), traces...)
}

// assertSlack checks the n-th Slack request: {"text","blocks"} with the rule name, state, the value in the format of
// the notice (ms as seconds with one decimal) and the link to the alert. A resolved message says that the value is
// now on the good side of the rule: "is 0.1 s, with the rule above 1.0 s".
func (s *channelSuite) assertSlack(t *testing.T, event string, n int) {
	t.Helper()
	s.assertSent(t, s.slack, event, n)
	hits := s.receiver.got(s.slackPath)
	harness.Equal(t, "slack requests", len(hits), n)
	h := hits[n-1]
	harness.Equal(t, "method", h.method, http.MethodPost)
	var body struct {
		Text   string            `json:"text"`
		Blocks []json.RawMessage `json:"blocks"`
	}
	harness.DecodeJSON(t, string(h.body), &body)
	if body.Text == "" || len(body.Blocks) == 0 {
		t.Errorf("want text and blocks: %s", h.body)
	}
	value := "5.0 s" // slow
	if event == "resolved" {
		value = "is 0.1 s, with the rule above 1.0 s" // fast, against the threshold
	}
	// the decoded strings: JSON may write the & of the link as \u0026
	var payload any
	harness.DecodeJSON(t, string(h.body), &payload)
	text := strings.ToLower(strings.Join(jsonStrings(payload), "\n"))
	for _, want := range []string{"slow turns", event, value, s.alertLink(s.ruleID)} {
		if !strings.Contains(text, strings.ToLower(want)) {
			t.Errorf("the slack message lacks %q: %s", want, h.body)
		}
	}
	s.assertNoTraceData(t, h.body)
}

// jsonStrings are the string values of a decoded JSON document.
func jsonStrings(v any) []string {
	switch v := v.(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, item := range v {
			out = append(out, jsonStrings(item)...)
		}
		return out
	case map[string]any:
		var out []string
		for _, item := range v {
			out = append(out, jsonStrings(item)...)
		}
		return out
	}
	return nil
}

// Deliveries: a 5xx stays pending, attempts + 1, next attempt 1 min
// later; any other 4xx is failed at once; last_reason is never the response body.
func TestDeliveryRetryAndFailure(t *testing.T) {
	r := newReceiver(t)
	r.answer("/busy", http.StatusServiceUnavailable)
	r.answer("/refused", http.StatusBadRequest)
	f := newFixtureWith(t, "alert-retry", harness.WithEnv(privateEnv, "1"))
	channel := func(name string) string {
		return f.createChannel(t, map[string]any{"name": name, "type": "webhook", "url": r.URL + "/" + name}).ID
	}
	busy, refused := channel("busy"), channel("refused")
	f.fire(t, f.ruleTo(t, busy, refused))

	start := time.Now()
	f.deliver(t)
	first := f.assertAttempt(t, busy, "pending", 1, http.StatusServiceUnavailable)
	assertNextAttemptInOneMinute(t, first, start)
	f.assertAttempt(t, refused, "failed", 1, http.StatusBadRequest)

	f.deliver(t)
	harness.Equal(t, "requests while the retry is not due and the other has failed",
		[2]int{len(r.got("/busy")), len(r.got("/refused"))}, [2]int{1, 1})

	r.answer("/busy", 0)
	r.answer("/refused", 0)
	// there is no clock route: every delivery of the project is made due by SQL, the failed one included
	harness.Exec(t, `update alert_delivery set next_attempt_at = now() where tenant_id = $1`, f.tenant.TenantID)
	f.deliver(t)
	second := f.assertAttempt(t, busy, "sent", 2, http.StatusOK)
	harness.Deref(t, second.SentAt, "sent_at")
	hits := r.got("/busy")
	harness.Equal(t, "requests to the busy receiver", len(hits), 2)
	harness.Equal(t, "webhook-id of both attempts",
		[2]string{hits[0].header.Get("webhook-id"), hits[1].header.Get("webhook-id")}, [2]string{first.ID, first.ID})
	harness.Equal(t, "a failed delivery is not sent again", len(r.got("/refused")), 1)
}

// assertNextAttemptInOneMinute: "next_attempt_at = now + 1 min" after the first attempt, of a run started at start.
func assertNextAttemptInOneMinute(t *testing.T, row deliveryRow, start time.Time) {
	t.Helper()
	if d := row.NextAttempt.Sub(start); d < 55*time.Second || d > 75*time.Second {
		t.Errorf("next attempt %s after the run, want 1 minute", d)
	}
}

// assertAttempt checks the only delivery of a channel after an attempt, in the database and in the API.
func (f *fixture) assertAttempt(t *testing.T, channelID, status string, attempts, httpStatus int) deliveryRow {
	t.Helper()
	row := harness.Only(t, deliveries(t, channelID), "deliveries")
	harness.Equal(t, "status, attempts, last_status",
		[3]any{row.Status, row.Attempts, harness.Deref(t, row.LastStatus, "last_status")}, [3]any{status, attempts, httpStatus})
	harness.Equal(t, "sent_at set", row.SentAt != nil, status == "sent")
	last := f.lastDelivery(t, channelID)
	harness.Equal(t, "lastDelivery event, status, httpStatus",
		[3]any{last.Event, last.Status, harness.Deref(t, last.HTTPStatus, "httpStatus")}, [3]any{"firing", status, httpStatus})
	assertNoneOf(t, "the reason", row.LastReason+" "+last.Reason, receiverNote)
	return row
}
