//go:build integration

package analytics

// The turns of getTurnMetrics per agent and per service, and the model calls of getModelCallMetrics with by=agent or
// by=service. Every expected group is worked out by hand from the spans written here.

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type groupDay struct {
	Day   string `json:"day"`
	Turns int    `json:"turns"`
}

type agentRef struct {
	ID   string  `json:"id"`
	Name *string `json:"name"`
}

type agentTurns struct {
	Agent *agentRef  `json:"agent"`
	Turns int        `json:"turns"`
	Days  []groupDay `json:"days"`
}

type serviceTurns struct {
	Service *string    `json:"service"`
	Turns   int        `json:"turns"`
	Days    []groupDay `json:"days"`
}

type otherTurns struct {
	Turns int        `json:"turns"`
	Days  []groupDay `json:"days"`
}

type turnGroups struct {
	Total struct {
		Turns          int `json:"turns"`
		StartedOutside int `json:"startedOutside"`
	} `json:"total"`
	Days          []groupDay     `json:"days"`
	Agents        []agentTurns   `json:"agents"`
	OtherAgents   *otherTurns    `json:"otherAgents"`
	Services      []serviceTurns `json:"services"`
	OtherServices *otherTurns    `json:"otherServices"`
}

type groupCallDay struct {
	Day    string        `json:"day"`
	Calls  int           `json:"calls"`
	Tokens *metricTokens `json:"tokens"`
}

type callGroup struct {
	Key    *string        `json:"key"`
	Name   *string        `json:"name"`
	Calls  int            `json:"calls"`
	Tokens *metricTokens  `json:"tokens"`
	Days   []groupCallDay `json:"days"`
}

type otherCalls struct {
	Calls  int            `json:"calls"`
	Tokens *metricTokens  `json:"tokens"`
	Days   []groupCallDay `json:"days"`
}

type callGroups struct {
	Total struct {
		Calls          figureOf[int]          `json:"calls"`
		StartedOutside int                    `json:"startedOutside"`
		Tokens         figureOf[metricTokens] `json:"tokens"`
	} `json:"total"`
	Days        []groupCallDay `json:"days"`
	Groups      []callGroup    `json:"groups"`
	OtherGroups *otherCalls    `json:"otherGroups"`
}

func (m metricsSuite) turnGroups(t *testing.T, a dataAccount, window string) turnGroups {
	t.Helper()
	return readEnv[turnGroups](t, m, a, "/metrics/turns?"+window)
}

func (m metricsSuite) callGroups(t *testing.T, a dataAccount, window, by string) callGroups {
	t.Helper()
	return readEnv[callGroups](t, m, a, "/metrics/model-calls?"+window+"&by="+by)
}

// agentIDs are the ids of the agents of the environment by name, as its list of agents gives them.
func (m metricsSuite) agentIDs(t *testing.T, a dataAccount) map[string]string {
	t.Helper()
	ids := map[string]string{}
	for _, agent := range readEnv[[]agentRef](t, m, a, "/agents?"+harness.Window) {
		if agent.Name != nil {
			ids[*agent.Name] = agent.ID
		}
	}
	return ids
}

// series is a number of units, in the range and per day.
type series struct {
	Total int
	Days  map[string]int
}

func (s *series) add(total int, day string, units int) {
	s.Total += total
	if day != "" {
		s.Days[day] += units
	}
}

func turnSeries(total int, days []groupDay, into *series) {
	into.add(total, "", 0)
	for _, d := range days {
		into.add(0, d.Day, d.Turns)
	}
}

func callSeries(total int, days []groupCallDay, into *series) {
	into.add(total, "", 0)
	for _, d := range days {
		into.add(0, d.Day, d.Calls)
	}
}

// turnsAddUp fails unless the agents and the services, each with its other group, add up to the total, in the range
// and on each day.
func (m metricsSuite) turnsAddUp(t *testing.T, a dataAccount, window string) {
	t.Helper()
	got := m.turnGroups(t, a, window)
	total := series{Days: map[string]int{}}
	turnSeries(got.Total.Turns, got.Days, &total)
	agents, services := series{Days: map[string]int{}}, series{Days: map[string]int{}}
	for _, g := range got.Agents {
		turnSeries(g.Turns, g.Days, &agents)
	}
	for _, g := range got.Services {
		turnSeries(g.Turns, g.Days, &services)
	}
	if other := got.OtherAgents; other != nil {
		turnSeries(other.Turns, other.Days, &agents)
	}
	if other := got.OtherServices; other != nil {
		turnSeries(other.Turns, other.Days, &services)
	}
	assertSame(t, "turns of the agents", agents, total)
	assertSame(t, "turns of the services", services, total)
}

// callsAddUp fails unless the groups by agent and by service, with the other group, add up to the total, in the range
// and on each day.
func (m metricsSuite) callsAddUp(t *testing.T, a dataAccount, window string) {
	t.Helper()
	for _, by := range []string{"agent", "service"} {
		got := m.callGroups(t, a, window, by)
		total, groups := series{Days: map[string]int{}}, series{Days: map[string]int{}}
		callSeries(harness.Deref(t, got.Total.Calls.Value, "calls"), got.Days, &total)
		for _, g := range got.Groups {
			callSeries(g.Calls, g.Days, &groups)
		}
		if other := got.OtherGroups; other != nil {
			callSeries(other.Calls, other.Days, &groups)
		}
		assertSame(t, "calls by "+by, groups, total)
	}
}

// sameWithoutBy fails unless the model calls without by have null groups and equal the response with by in all else.
func (m metricsSuite) sameWithoutBy(t *testing.T, a dataAccount, window string) {
	t.Helper()
	read := func(query string) map[string]any {
		r := harness.Get(t, m.s, a.cred, a.tenant.API()+"/metrics/model-calls?"+window+query).RequireStatus(t, http.StatusOK)
		r.ValidateContract(t)
		return r.Map(t)
	}
	plain := read("")
	for _, key := range []string{"groups", "otherGroups"} {
		value, present := plain[key]
		harness.Equal(t, key+" without by is present and null", [2]bool{present, value == nil}, [2]bool{true, true})
	}
	for _, by := range []string{"agent", "service"} {
		grouped := read("&by=" + by)
		grouped["groups"], grouped["otherGroups"] = nil, nil
		assertSame(t, "all but the groups, by "+by, grouped, plain)
	}
}

// agentAt is an agent span of the trace, from and to ms after the start of the day.
func agentAt(agent string, trace, span, parent int, day string, from, to int) harness.OTLPSpan {
	return harness.AgentSpan(agent, harness.SpanOptions{
		Trace: trace, Span: span, Parent: parent, At: day + "T00:00:00Z", From: from, To: to,
	})
}

// chatAt is a model call that starts at from and lasts 100 ms, with the same tokens in and out; zero reports none.
func chatAt(trace, span, parent int, day string, from, tokens int) harness.OTLPSpan {
	attrs := modelAttrs("chat", "openai", "gpt-a")
	if tokens != 0 {
		attrs = append(attrs, usage(tokens, tokens)...)
	}
	return spanAt(trace, span, parent, day, "chat", from, from+100, attrs...)
}

// servicesAccount holds five turns, each with one call. Day 1: support (web), billing (batch, no tokens) and a trace
// with no agent whose root is of edge and whose call is of web. Day 2: support twice, of web and of no service.
func (m metricsSuite) servicesAccount(t *testing.T) dataAccount {
	t.Helper()
	a := m.account(t, "metrics-groups")
	send := func(service string, spans ...harness.OTLPSpan) {
		harness.IngestOK(t, m.s, a.tenant.Secret, harness.RequestBody(service, spans...))
	}
	// First versions of a turn and of its call: a span received again counts once, with its latest version.
	send("draft", agentAt("drafter", 1, 1, 0, metricDay2, 0, 1000), chatAt(1, 2, 1, metricDay2, 100, 900))
	send("web",
		agentAt("support", 1, 1, 0, metricDay1, 0, 1000), chatAt(1, 2, 1, metricDay1, 100, 10),
		agentAt("support", 2, 1, 0, metricDay2, 0, 1000), chatAt(2, 2, 1, metricDay2, 100, 20))
	send("batch", agentAt("billing", 3, 1, 0, metricDay1, 0, 1000), chatAt(3, 2, 1, metricDay1, 100, 0))
	send("edge", spanAt(4, 1, 0, metricDay1, "POST /chat", 0, 1000, harness.Attribute("http.request.method", "POST")))
	send("web", chatAt(4, 2, 1, metricDay1, 100, 40))
	harness.IngestOK(t, m.s, a.tenant.Secret, harness.ExportRequest(harness.ExportOptions{
		Spans: []harness.OTLPSpan{agentAt("support", 5, 1, 0, metricDay2, 0, 1000), chatAt(5, 2, 1, metricDay2, 100, 50)},
	}))
	return a
}

// onDays are the turns of day 1 and day 2; a day with none is not listed.
func onDays(first, second int) []groupDay {
	var days []groupDay
	if first > 0 {
		days = append(days, groupDay{Day: metricDay1, Turns: first})
	}
	if second > 0 {
		days = append(days, groupDay{Day: metricDay2, Turns: second})
	}
	return days
}

func (m metricsSuite) turnsPerGroup(t *testing.T, a dataAccount) {
	got := m.turnGroups(t, a, harness.Window)
	ids := m.agentIDs(t, a)
	agent := func(name string) *agentRef { return &agentRef{ID: ids[name], Name: new(name)} }
	// Most turns first, then name, null last.
	assertSame(t, "agents", got.Agents, []agentTurns{
		{Agent: agent("support"), Turns: 3, Days: onDays(1, 2)},
		{Agent: agent("billing"), Turns: 1, Days: onDays(1, 0)},
		{Turns: 1, Days: onDays(1, 0)},
	})
	assertSame(t, "services", got.Services, []serviceTurns{
		{Service: new("web"), Turns: 2, Days: onDays(1, 1)},
		{Service: new("batch"), Turns: 1, Days: onDays(1, 0)},
		{Service: new("edge"), Turns: 1, Days: onDays(1, 0)},
		{Turns: 1, Days: onDays(0, 1)},
	})
	assertSame(t, "other groups", []*otherTurns{got.OtherAgents, got.OtherServices}, []*otherTurns{nil, nil})
}

// callsOf is a group with its calls of day 1 and day 2 and their tokens, in and out the same; a day with no call is not
// listed, and a count of zero tokens is a group or day that measured none.
func callsOf(key, name *string, first, firstTokens, second, secondTokens int) callGroup {
	tokens := func(calls, sum int) *metricTokens {
		if sum == 0 {
			return nil
		}
		return tokensOf(calls, calls, sum, sum)
	}
	group := callGroup{Key: key, Name: name, Calls: first + second, Tokens: tokens(first+second, firstTokens+secondTokens)}
	if first > 0 {
		group.Days = append(group.Days, groupCallDay{Day: metricDay1, Calls: first, Tokens: tokens(first, firstTokens)})
	}
	if second > 0 {
		group.Days = append(group.Days, groupCallDay{Day: metricDay2, Calls: second, Tokens: tokens(second, secondTokens)})
	}
	return group
}

func (m metricsSuite) callsPerGroup(t *testing.T, a dataAccount) {
	ids := m.agentIDs(t, a)
	agent := m.callGroups(t, a, harness.Window, "agent")
	support, billing := ids["support"], ids["billing"]
	assertSame(t, "by agent", agent.Groups, []callGroup{
		callsOf(&support, new("support"), 1, 10, 2, 70),
		callsOf(&billing, new("billing"), 1, 0, 0, 0),
		callsOf(nil, nil, 1, 40, 0, 0),
	})
	service := m.callGroups(t, a, harness.Window, "service")
	assertSame(t, "by service", service.Groups, []callGroup{
		callsOf(new("web"), new("web"), 2, 50, 1, 20),
		callsOf(new("batch"), new("batch"), 1, 0, 0, 0),
		callsOf(nil, nil, 0, 0, 1, 50),
	})
	assertSame(t, "other groups", []*otherCalls{agent.OtherGroups, service.OtherGroups}, []*otherCalls{nil, nil})
}

func (m metricsSuite) invalidBy(t *testing.T, a dataAccount) {
	for _, by := range []string{"model", "Agent", "agent,service"} {
		r := harness.Get(t, m.s, a.cred, a.tenant.API()+"/metrics/model-calls?"+harness.Window+"&by="+by)
		harness.AssertInvalid(t, r, "by")
	}
}

// agentsOfCalls reads the agent of each call. Trace 1 has two agents, alpha then beta: a call inside each, one between
// them (alpha, the newest turn started not after it) and one before both (beta, the newest of the trace). Trace 2 is a
// turn of alpha with the sub-agent gamma and, below a plain span, the sub-agent delta: their calls count in alpha.
// Trace 3 has no agent. The agent of trace 4 has an id and no name: its key is the id and its name is null.
func (m metricsSuite) agentsOfCalls(t *testing.T) {
	a := m.account(t, "metrics-call-agents", []harness.OTLPSpan{
		spanAt(1, 1, 0, metricDay1, "POST /chat", 0, 6000),
		agentAt("alpha", 1, 2, 1, metricDay1, 100, 2000),
		agentAt("beta", 1, 3, 1, metricDay1, 3000, 5000),
		chatAt(1, 4, 2, metricDay1, 200, 1),
		chatAt(1, 5, 3, metricDay1, 3100, 2),
		chatAt(1, 6, 1, metricDay1, 2500, 3),
		chatAt(1, 7, 1, metricDay1, 50, 4),

		agentAt("alpha", 2, 1, 0, metricDay1, 0, 5000),
		agentAt("gamma", 2, 2, 1, metricDay1, 1000, 4000),
		chatAt(2, 3, 2, metricDay1, 2000, 5),
		chatAt(2, 4, 1, metricDay1, 4500, 6),
		spanAt(2, 5, 1, metricDay1, "plan", 4100, 4900),
		agentAt("delta", 2, 6, 5, metricDay1, 4200, 4800),
		chatAt(2, 7, 6, metricDay1, 4300, 8),

		spanAt(3, 1, 0, metricDay1, "POST /chat", 0, 1000),
		chatAt(3, 2, 1, metricDay1, 100, 7),

		spanAt(4, 1, 0, metricDay1, "invoke_agent", 0, 1000, harness.Attribute("gen_ai.operation.name", "invoke_agent"),
			harness.Attribute("gen_ai.agent.id", "agent-42")),
		chatAt(4, 2, 1, metricDay1, 100, 9),
		chatAt(4, 3, 1, metricDay1, 300, 10),
	})
	ids := m.agentIDs(t, a)
	alpha, beta := ids["alpha"], ids["beta"]
	assertSame(t, "by agent", m.callGroups(t, a, harness.Window, "agent").Groups, []callGroup{
		callsOf(&alpha, new("alpha"), 5, 23, 0, 0),
		callsOf(&beta, new("beta"), 2, 6, 0, 0),
		callsOf(new("agent-42"), nil, 2, 19, 0, 0),
		callsOf(nil, nil, 1, 7, 0, 0),
	})
	turns := m.turnGroups(t, a, harness.Window)
	onlyID := harness.Find(t, turns.Agents, "the turns of agent-42", func(g agentTurns) bool {
		return g.Agent != nil && g.Agent.ID == "agent-42"
	})
	assertSame(t, "agent with only an id", onlyID.Agent, agentRef{ID: "agent-42"})
	m.turnsAddUp(t, a, harness.Window)
	m.callsAddUp(t, a, harness.Window)
}

// agentsReceivedOutside reads calls in the range whose agent span is received outside it. Trace 1: the only agent,
// alpha, received after. Trace 2: beta is received in the range and gamma after it; each call counts in its own. Trace 3:
// delta is received just before the range. The turns of alpha, gamma and delta are not turns of the range.
func (m metricsSuite) agentsReceivedOutside(t *testing.T) {
	a := m.account(t, "metrics-agent-outside", []harness.OTLPSpan{agentAt("delta", 3, 1, 0, metricDay1, 0, 1000)})
	from := receiptCut()
	harness.IngestOK(t, m.s, a.tenant.Secret, harness.RequestBody("metrics-agent",
		chatAt(1, 2, 1, metricDay1, 100, 1),
		agentAt("beta", 2, 1, 0, metricDay1, 100, 1000),
		chatAt(2, 2, 1, metricDay1, 200, 2),
		chatAt(2, 4, 3, metricDay1, 2100, 3),
		chatAt(3, 2, 1, metricDay1, 100, 4)))
	cut := receiptCut()
	harness.IngestOK(t, m.s, a.tenant.Secret, harness.RequestBody("metrics-agent",
		agentAt("alpha", 1, 1, 0, metricDay1, 0, 1000), agentAt("gamma", 2, 3, 0, metricDay1, 2000, 5000)))
	window := "from=" + from + "&to=" + cut
	ids := m.agentIDs(t, a)
	alpha, beta, gamma, delta := ids["alpha"], ids["beta"], ids["gamma"], ids["delta"]
	// The calls started on a day the range does not touch: they are in their group and on no day.
	want := []callGroup{
		callsOf(&alpha, new("alpha"), 1, 1, 0, 0),
		callsOf(&beta, new("beta"), 1, 2, 0, 0),
		callsOf(&delta, new("delta"), 1, 4, 0, 0),
		callsOf(&gamma, new("gamma"), 1, 3, 0, 0),
	}
	for i := range want {
		want[i].Days = []groupCallDay{}
	}
	assertSame(t, "by agent", m.callGroups(t, a, window, "agent").Groups, want)
	turns := m.turnGroups(t, a, window)
	harness.Equal(t, "turns of the range are the ones of health", turns.Total.Turns, m.health(t, a, window).Turns)
	for _, g := range turns.Agents {
		if g.Agent != nil && g.Agent.ID != beta {
			t.Errorf("turns of the range list the agent %s, received outside it", harness.JSON(t, g.Agent))
		}
	}
	m.turnsAddUp(t, a, window)
}

// serviceSpan is a span sent in its own request, under the service.
type serviceSpan struct {
	service string
	span    harness.OTLPSpan
}

// serviceWithoutAgent reads the service of turns with no agent span: that of the first root span of the trace, even when
// a child of another service starts before it, and that of its earliest span when no root was received.
func (m metricsSuite) serviceWithoutAgent(t *testing.T) {
	cases := []struct {
		name, want string
		spans      []serviceSpan
	}{
		{name: "a child starts before the root", want: "root-svc", spans: []serviceSpan{
			{"child-svc", chatAt(1, 2, 1, metricDay1, 0, 1)},
			{"root-svc", spanAt(1, 1, 0, metricDay1, "POST /chat", 1000, 3000)},
		}},
		{name: "no root was received", want: "early-svc", spans: []serviceSpan{
			{"late-svc", chatAt(2, 3, 99, metricDay1, 500, 1)},
			{"early-svc", chatAt(2, 2, 99, metricDay1, 100, 1)},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := m.account(t, "metrics-service-no-agent")
			for _, s := range c.spans {
				harness.IngestOK(t, m.s, a.tenant.Secret, harness.RequestBody(s.service, s.span))
			}
			assertSame(t, "services", m.turnGroups(t, a, harness.Window).Services, []serviceTurns{
				{Service: new(c.want), Turns: 1, Days: onDays(1, 0)},
			})
		})
	}
}

// manyGroups is 52 agents, each of its own service, with one turn and one call, on two days; the first has one more.
// Both lists hold 50 groups and sum the last two names in the other group.
func (m metricsSuite) manyGroups(t *testing.T) {
	a := m.account(t, "metrics-many-groups")
	services, spans := []string{}, map[string][]harness.OTLPSpan{}
	for i := range 53 {
		n := strconv.Itoa(100 + i%52)
		day := []string{metricDay1, metricDay2}[i%2]
		if i < 52 {
			services = append(services, "svc-"+n)
		} else {
			day = metricDay2
		}
		spans["svc-"+n] = append(spans["svc-"+n],
			agentAt("agent-"+n, i+1, 1, 0, day, 0, 1000), chatAt(i+1, 2, 1, day, 100, 1))
	}
	harness.IngestOK(t, m.s, a.tenant.Secret, harness.ServicesExport(services, spans))

	turns := m.turnGroups(t, a, harness.Window)
	harness.Equal(t, "rows", [2]int{len(turns.Agents), len(turns.Services)}, [2]int{50, 50})
	first := harness.First(t, turns.Agents, "agents")
	harness.Equal(t, "first agent", harness.Deref(t, harness.Deref(t, first.Agent, "agent").Name, "name"), "agent-100")
	harness.Equal(t, "last service", harness.Deref(t, turns.Services[49].Service, "service"), "svc-149")
	other := &otherTurns{Turns: 2, Days: onDays(1, 1)}
	assertSame(t, "other agents and services", []*otherTurns{turns.OtherAgents, turns.OtherServices}, []*otherTurns{other, other})
	for _, by := range []string{"agent", "service"} {
		got := m.callGroups(t, a, harness.Window, by)
		harness.Equal(t, "call rows by "+by, len(got.Groups), 50)
		harness.Equal(t, "first calls by "+by, harness.First(t, got.Groups, "groups").Calls, 2)
		rest := callsOf(nil, nil, 1, 1, 1, 1)
		assertSame(t, "other calls by "+by, got.OtherGroups, otherCalls{Calls: rest.Calls, Tokens: rest.Tokens, Days: rest.Days})
	}
	m.turnsAddUp(t, a, harness.Window)
	m.callsAddUp(t, a, harness.Window)
}

// groupsStartedOutside reads a turn and a call that start on a day the range does not touch: they count in their group
// and on no day.
func (m metricsSuite) groupsStartedOutside(t *testing.T) {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	day := func(offset int) string { return today.AddDate(0, 0, offset).Format(time.DateOnly) }
	a := m.account(t, "metrics-groups-outside", []harness.OTLPSpan{
		agentAt("support", 1, 1, 0, day(0), 0, 1000), chatAt(1, 2, 1, day(0), 100, 1),
		agentAt("support", 2, 1, 0, day(-10), 0, 1000), chatAt(2, 2, 1, day(-10), 100, 2),
	})
	window := "from=" + day(-1) + "T00:00:00Z&to=" + day(2) + "T00:00:00Z"
	turns := m.turnGroups(t, a, window)
	harness.Equal(t, "started outside", turns.Total.StartedOutside, 1)
	days := []groupDay{{Day: day(0), Turns: 1}}
	group := harness.Only(t, turns.Agents, "agents")
	harness.Equal(t, "turns of the agent", group.Turns, 2)
	assertSame(t, "days of the agent", group.Days, days)
	assertSame(t, "services", turns.Services, []serviceTurns{{Service: new("metrics-agent"), Turns: 2, Days: days}})
	calls := harness.Only(t, m.callGroups(t, a, window, "service").Groups, "call groups")
	assertSame(t, "calls of the service", calls, callGroup{
		Key: new("metrics-agent"), Name: new("metrics-agent"), Calls: 2, Tokens: tokensOf(2, 2, 3, 3),
		Days: []groupCallDay{{Day: day(0), Calls: 1, Tokens: tokensOf(1, 1, 1, 1)}},
	})
	m.turnsAddUp(t, a, window)
	m.callsAddUp(t, a, window)
	m.sameWithoutBy(t, a, window)
}

func TestMetricsGroups(t *testing.T) {
	t.Parallel()
	m := metricsSuite{s: harness.StartServer(t)}
	a := m.servicesAccount(t)
	t.Run("turns per agent and per service", func(t *testing.T) { m.turnsPerGroup(t, a) })
	t.Run("model calls per agent and per service", func(t *testing.T) { m.callsPerGroup(t, a) })
	t.Run("the groups add up to the totals, and without by nothing else changes", func(t *testing.T) {
		m.turnsAddUp(t, a, harness.Window)
		m.callsAddUp(t, a, harness.Window)
		m.sameWithoutBy(t, a, harness.Window)
	})
	t.Run("an invalid by is a validation error", func(t *testing.T) { m.invalidBy(t, a) })
	t.Run("the agent of a call", m.agentsOfCalls)
	t.Run("the agent of a call whose agent span is received outside the range", m.agentsReceivedOutside)
	t.Run("the service of a turn with no agent span", m.serviceWithoutAgent)
	t.Run("groups past the 50 are summed in the other group", m.manyGroups)
	t.Run("units started outside the days of the range", m.groupsStartedOutside)
}
