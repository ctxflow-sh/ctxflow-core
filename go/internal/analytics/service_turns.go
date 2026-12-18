package analytics

import (
	"context"
	"regexp"
	"sort"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// The conversation and turn pages.: a
// conversation is the conversation label of the spans that carry its key, a turn is what the per-trace labelling finds.

// noRetrievalReason is why a kind that needs retrieval calls is unavailable when the environment has none.
const noRetrievalReason = "Needs retrieval calls: none recorded in this environment"

// omissionSpec is what a kind needs: the signals, and whether it needs a retrieval call in the environment.
var omissionSpecs = map[string]struct {
	requires       []Signal
	needsRetrieval bool
}{
	"no_retrieval":     {[]Signal{SignalAgentTurns, SignalTools}, true},
	"tool_failed":      {[]Signal{SignalTools}, false},
	"retrieval_failed": {[]Signal{SignalAgentTurns}, false},
	"stale_context":    {[]Signal{SignalRetrievalIDs, SignalSourceReads}, false},
}

// omissionKinds are the kinds the environment can compute and those it cannot, with their reason.
type kindSet struct {
	Available   map[string]bool
	Unavailable []UnavailableOmissionKind
}

// loadKindSet reads the signals, the retrieval probe and, for stale context, whether some item of the environment has a
// known source state.
func loadKindSet(ctx context.Context, tx db.TenantTx, env db.Environment) (kindSet, error) {
	present, err := loadSignals(ctx, tx, env)
	if err != nil {
		return kindSet{}, err
	}
	hasRetrieval, err := loadAnyRetrieval(ctx, tx, env)
	if err != nil {
		return kindSet{}, err
	}
	staleWhy, err := scopeStaleContext(ctx, tx, env, StaleContextScope{}, present, true)
	if err != nil {
		return kindSet{}, err
	}
	available, unavailable := splitKinds(kindReasons(present, hasRetrieval, staleWhy), "")
	out := kindSet{Available: map[string]bool{}, Unavailable: unavailable}
	for _, k := range available {
		out.Available[k] = true
	}
	return out, nil
}

// omissionsOfTurns is the omissions of these turns by turn ref, only of the available kinds.
func omissionsOfTurns(ctx context.Context, tx db.TenantTx, env db.Environment, memo *retrievesMemo, views []TurnView, kinds kindSet) (map[string][]Omission, error) {
	out := map[string][]Omission{}
	if len(views) == 0 || len(kinds.Available) == 0 {
		return out, nil
	}
	retrieving, err := agentsRetrieving(ctx, tx, env, memo, views)
	if err != nil {
		return nil, err
	}
	for _, v := range views {
		retrieves := v.AgentID == nil || retrieving[*v.AgentID]
		var kept []Omission
		for _, o := range omissionsOfTurn(v, retrieves) {
			if kinds.Available[o.Kind] {
				kept = append(kept, o)
			}
		}
		out[v.Ref] = kept
	}
	if !kinds.Available["stale_context"] {
		return out, nil
	}
	stale, err := staleOmissionsOf(ctx, tx, env, views)
	if err != nil {
		return nil, err
	}
	for ref, rows := range stale {
		out[ref] = append(out[ref], rows...)
	}
	return out, nil
}

// agentsRetrieving is, for each agent of the turns, whether it makes a retrieval call at all.
func agentsRetrieving(ctx context.Context, tx db.TenantTx, env db.Environment, memo *retrievesMemo, views []TurnView) (map[string]bool, error) {
	retrieving := map[string]bool{}
	for _, v := range views {
		if v.AgentID == nil {
			continue
		}
		if _, done := retrieving[*v.AgentID]; done {
			continue
		}
		ok, err := loadAgentRetrieves(ctx, tx, env, memo, *v.AgentID)
		if err != nil {
			return nil, err
		}
		retrieving[*v.AgentID] = ok
	}
	return retrieving, nil
}

// conversationFacts are the facts of a conversation that the list, the turn header and the neighbours share.
type conversationFacts struct {
	Key    string
	Turns  []TurnView
	Title  *string
	Topics ConversationTopics
	// Omissions of every turn, by turn ref.
	Omissions map[string][]Omission
}

func (f conversationFacts) counts() map[string]int {
	var all []Omission
	for _, t := range f.Turns {
		all = append(all, f.Omissions[t.Ref]...)
	}
	return countsByKind(all)
}

// loadConversationFacts loads and labels the traces of these conversations and builds their facts. One pass over the
// traces of all of them.
func loadConversationFacts(ctx context.Context, tx db.TenantTx, env db.Environment, keys []string, kinds kindSet) (map[string]conversationFacts, error) {
	traceIDs, err := loadTracesOfKeys(ctx, tx, env, keys)
	if err != nil {
		return nil, err
	}
	var all []string
	for _, k := range keys {
		all = append(all, traceIDs[k]...)
	}
	traces, err := loadDetailTraces(ctx, tx, env, all)
	if err != nil {
		return nil, err
	}
	turnsOf := map[string][]TurnView{}
	var every []TurnView
	for _, key := range keys {
		mine := turnsOfConversation(key, traceIDs[key], traces)
		turnsOf[key] = mine
		every = append(every, mine...)
	}
	omissions, err := omissionsOfTurns(ctx, tx, env, newRetrievesMemo(), every, kinds)
	if err != nil {
		return nil, err
	}
	topics, err := loadTopics(ctx, tx, env, keys, turnsOf)
	if err != nil {
		return nil, err
	}
	out := make(map[string]conversationFacts, len(keys))
	for _, key := range keys {
		out[key] = conversationFacts{
			Key: key, Turns: turnsOf[key], Title: titleOfConversation(key, traceIDs[key], traces), Topics: topics[key], Omissions: omissions,
		}
	}
	return out, nil
}

// turnsOfConversation is the turns of the conversation in the traces, in turn order.
func turnsOfConversation(key string, traceIDs []string, traces map[string]*DetailTrace) []TurnView {
	var mine []TurnView
	for _, id := range traceIDs {
		t, ok := traces[id]
		if !ok {
			continue
		}
		for _, v := range turnViewsOf(t) {
			if v.ConversationKey != nil && *v.ConversationKey == key {
				mine = append(mine, v)
			}
		}
	}
	sort.SliceStable(mine, func(i, j int) bool { return compareTurns(mine[i], mine[j]) < 0 })
	return mine
}

// titleOfConversation is the title of the newest version of a span of the conversation that declares one.
func titleOfConversation(key string, traceIDs []string, traces map[string]*DetailTrace) *string {
	var title *string
	var titleSeq int64 = -1
	for _, id := range traceIDs {
		t, ok := traces[id]
		if !ok {
			continue
		}
		for i := range t.Spans {
			s := &t.Spans[i]
			if s.ConversationKey != nil && *s.ConversationKey == key && s.ConversationTitle != nil && s.Seq > titleSeq {
				title, titleSeq = s.ConversationTitle, s.Seq
			}
		}
	}
	return title
}

// loadTopics reads what each conversation was about: one read of the items for every retrieval call of the page.
func loadTopics(ctx context.Context, tx db.TenantTx, env db.Environment, keys []string, turnsByKey map[string][]TurnView) (map[string]ConversationTopics, error) {
	perKey := map[string][]turnCalls{}
	var retrievals []*DetailSpan
	for _, key := range keys {
		for _, v := range turnsByKey[key] {
			calls := callsOfTurn(v.Trace, v.SpanID)
			perKey[key] = append(perKey[key], turnCalls{v: v, calls: calls})
			for _, c := range calls {
				if callKindOf(c) == "retrieval" {
					retrievals = append(retrievals, c)
				}
			}
		}
	}
	items, err := loadItems(ctx, tx, env, retrievals, maxItemsPerCall)
	if err != nil {
		return nil, err
	}
	out := make(map[string]ConversationTopics, len(keys))
	for _, key := range keys {
		out[key] = topicsOfTurns(perKey[key], items)
	}
	return out, nil
}

// ConversationQuery is the filters and the page of the conversation list.
type ConversationQuery struct {
	From, To time.Time
	Agent    string
	User     string
	Document string
	Active   bool
	Kind     string
	Limit    int
	Cursor   string
}

// position is the keyset position of a conversation: its first start and its key.
type position struct {
	First time.Time
	Key   string
}

// pgTime is a time as Postgres prints a timestamptz (`2026-11-18 18:24:05.729+00`).
func pgTime(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05.999999") + "+00" }

var pgTimeLayouts = []string{"2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999Z07"}

func parsePGTime(s string) (time.Time, bool) {
	for _, layout := range pgTimeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func decodePosition(cursor string) (position, error) {
	parts := decodeCursor(cursor)
	if len(parts) < 2 {
		return position{}, invalidCursor()
	}
	first, firstOK := parts[0].(string)
	key, keyOK := parts[1].(string)
	if !firstOK || !keyOK || !validCursorTime(first) {
		return position{}, invalidCursor()
	}
	t, ok := parsePGTime(first)
	if !ok {
		return position{}, invalidCursor()
	}
	return position{First: t, Key: key}, nil
}

// readAgentScoped runs fn in a read of the environment after checking that the agent (when set) has a turn span in the window.
func readAgentScoped[T any](ctx context.Context, s *Service, c tenant.Context, environmentID, agent string, from, to time.Time,
	fn func(ctx context.Context, tx db.TenantTx, env db.Environment) (T, error)) (T, error) {
	var out T
	err := s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := s.requireAgent(ctx, tx, env, agent, from, to); err != nil {
			return err
		}
		var err error
		out, err = fn(ctx, tx, env)
		return err
	})
	return out, err
}

func (s *Service) requireAgent(ctx context.Context, tx db.TenantTx, env db.Environment, agent string, from, to time.Time) error {
	if agent == "" {
		return nil
	}
	found, err := loadAgentInWindow(ctx, tx, env, agent, from, to)
	if err != nil {
		return err
	}
	if !found {
		return apierr.New(apierr.NotFound, "Agent not found")
	}
	return nil
}

// ListConversations is the conversations of the environment that match q.
func (s *Service) ListConversations(ctx context.Context, c tenant.Context, environmentID string, q ConversationQuery) (ConversationPage, error) {
	return readAgentScoped(ctx, s, c, environmentID, q.Agent, q.From, q.To, func(ctx context.Context, tx db.TenantTx, env db.Environment) (ConversationPage, error) {
		return listConversations(ctx, tx, env, q)
	})
}

// listConversations reads candidate batches of the filters and keeps the conversations whose turns pass them.
func listConversations(ctx context.Context, tx db.TenantTx, env db.Environment, q ConversationQuery) (ConversationPage, error) {
	kinds, err := loadKindSet(ctx, tx, env)
	if err != nil {
		return ConversationPage{}, err
	}
	// A kind the environment cannot compute lists nothing: its rows would be false.
	if q.Kind != "" && !kinds.Available[q.Kind] {
		return ConversationPage{Items: []ConversationSummary{}, OmissionKindsUnavailable: kinds.Unavailable}, nil
	}
	scan := &conversationScan{
		tx: tx, env: env, q: q, kinds: kinds, firstText: map[string]string{}, items: []ConversationSummary{},
		filters: candidateFilters{From: q.From, To: q.To, Active: q.Active, Agent: q.Agent, User: q.User, Document: q.Document},
	}
	if q.Cursor != "" {
		p, err := decodePosition(q.Cursor)
		if err != nil {
			return ConversationPage{}, err
		}
		scan.after = &p
	}
	for batch := 0; batch < 10 && len(scan.items) <= q.Limit && !scan.exhausted; batch++ {
		if err := scan.next(ctx); err != nil {
			return ConversationPage{}, err
		}
	}
	page := scan.items[:min(len(scan.items), q.Limit)]
	var scanned *position
	if !scan.exhausted {
		scanned = scan.after
	}
	return ConversationPage{Items: page, NextCursor: nextConversationCursor(len(scan.items) > q.Limit, page, scan.firstText, scanned), OmissionKindsUnavailable: kinds.Unavailable}, nil
}

// conversationScan is the state of a list read: candidates come in batches, and the ones whose turns pass the filters are kept.
type conversationScan struct {
	tx      db.TenantTx
	env     db.Environment
	q       ConversationQuery
	kinds   kindSet
	filters candidateFilters
	after   *position
	items   []ConversationSummary
	// firstText is the first start of each item as the database prints it: a cursor keeps its microseconds.
	firstText map[string]string
	exhausted bool
}

// next reads one batch of candidates and keeps those that pass the turn filters.
func (c *conversationScan) next(ctx context.Context) error {
	cands, err := loadCandidates(ctx, c.tx, c.env, c.filters, c.after, c.q.Limit+1)
	if err != nil {
		return err
	}
	c.exhausted = len(cands) < c.q.Limit+1
	if len(cands) == 0 {
		return nil
	}
	keys := make([]string, len(cands))
	for i, cand := range cands {
		keys[i] = cand.Key
	}
	facts, err := loadConversationFacts(ctx, c.tx, c.env, keys, c.kinds)
	if err != nil {
		return err
	}
	for _, cand := range cands {
		c.keep(cand, facts[cand.Key])
		if len(c.items) > c.q.Limit {
			break
		}
	}
	return nil
}

// keep moves the scan past the candidate and adds it to the items when its turns pass the filters.
func (c *conversationScan) keep(cand candidate, f conversationFacts) {
	if cand.FirstSeen != nil {
		c.after = &position{First: *cand.FirstSeen, Key: cand.Key}
	}
	counts := f.counts()
	if !matchesTurnFilters(f, counts, c.q) {
		return
	}
	if cand.FirstSeen != nil {
		c.firstText[f.Key] = pgTime(*cand.FirstSeen)
	}
	c.items = append(c.items, conversationSummaryOf(c.env, cand, f, counts, c.kinds))
}

// matchesTurnFilters is whether the turns of a candidate conversation satisfy the agent, user and kind filters.
func matchesTurnFilters(f conversationFacts, counts map[string]int, q ConversationQuery) bool {
	// A candidate holds a match somewhere in a trace; the turns decide.
	if len(f.Turns) == 0 {
		return false
	}
	if q.Agent != "" && !anyTurn(f.Turns, func(t TurnView) bool { return t.AgentID != nil && *t.AgentID == q.Agent }) {
		return false
	}
	if q.User != "" && !anyTurn(f.Turns, func(t TurnView) bool { return t.Turn.EndUser != nil && *t.Turn.EndUser == q.User }) {
		return false
	}
	return q.Kind == "" || counts[q.Kind] > 0
}

func anyTurn(turns []TurnView, f func(TurnView) bool) bool {
	for _, t := range turns {
		if f(t) {
			return true
		}
	}
	return false
}

func conversationSummaryOf(env db.Environment, cand candidate, f conversationFacts, counts map[string]int, kinds kindSet) ConversationSummary {
	first := f.Turns[0]
	var principal *string
	for _, t := range f.Turns {
		if t.Turn.EndUser != nil {
			principal = t.Turn.EndUser
			break
		}
	}
	at := func(t *time.Time) string {
		switch {
		case t != nil:
			return wire.ISO(*t)
		case first.Turn.StartedAt != nil:
			return wire.ISO(*first.Turn.StartedAt)
		}
		return wire.ISO(time.Unix(0, 0))
	}
	ref := trace.ConversationRefOf(env.EnvironmentID, f.Key)
	return ConversationSummary{
		ID: ref, Ref: ref, Key: f.Key, Agent: agentRefOfTurn(first), PrincipalRef: principal,
		FirstSeen: at(cand.FirstSeen), LastSeen: at(cand.LastSeen), TurnCount: len(f.Turns), Topics: f.Topics, Title: f.Title,
		OmissionsByKind: omissionCountsOf(kinds.Available, counts), OmissionKindsUnavailable: kinds.Unavailable,
	}
}

// nextConversationCursor is the cursor of a page. A full page continues after its last item; a read that spent its
// batches before it found a full page continues after the last candidate it scanned: a short page is fine, a lost page
// is not.
func nextConversationCursor(full bool, page []ConversationSummary, firstText map[string]string, scanned *position) *string {
	if full && len(page) > 0 {
		last := page[len(page)-1]
		text, ok := firstText[last.Key]
		if !ok {
			return nil
		}
		c := encodeCursor(text, last.Key)
		return &c
	}
	if scanned == nil {
		return nil
	}
	c := encodeCursor(pgTime(scanned.First), scanned.Key)
	return &c
}

// turnSummaryOf is the wire form of a turn. seq is its 1-based place in its conversation.
func turnSummaryOf(v TurnView, seq *int, counts OmissionCounts) TurnSummary {
	return TurnSummary{
		ID: v.Ref, Ref: v.Ref, ConversationRef: v.ConversationRef, Seq: seq, TraceID: v.TraceID,
		StartedAt: isoPtr(v.Turn.StartedAt), EndedAt: isoPtr(v.Turn.EndedAt), TokensIn: v.Turn.TokensIn, TokensOut: v.Turn.TokensOut,
		Model: v.Turn.Model, Status: shownStatus(&v.Turn.Status, v.Turn.EndedAt), OmissionsByKind: counts,
	}
}

var turnRefPattern = regexp.MustCompile(`^([0-9a-fA-F]+)-([0-9a-fA-F]+)$`)

// parseTurnRef is the trace and span a turn ref names, or ok false when the text is no turn ref.
func parseTurnRef(ref string) (traceID, spanID string, ok bool) {
	m := turnRefPattern.FindStringSubmatch(ref)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// loadTurn is the turn of a ref and its trace, labelled; nil when the ref is no turn of the environment.
func loadTurn(ctx context.Context, tx db.TenantTx, env db.Environment, ref string) (*TurnView, error) {
	traceID, spanID, ok := parseTurnRef(ref)
	if !ok {
		return nil, nil
	}
	traces, err := loadDetailTraces(ctx, tx, env, []string{traceID})
	if err != nil {
		return nil, err
	}
	t, ok := traces[traceID]
	if !ok {
		return nil, nil
	}
	for _, v := range turnViewsOf(t) {
		if v.SpanID == spanID {
			return &v, nil
		}
	}
	return nil, nil
}

// ListConversationTurns is the turns of a conversation in time order. The cursor is the ref of the last turn of the
// previous page.
func (s *Service) ListConversationTurns(ctx context.Context, c tenant.Context, environmentID, conversationRef string, limit int, cursor string) (out TurnPage, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		notFound := apierr.New(apierr.NotFound, "Conversation not found")
		key, ok, err := findConversationKey(ctx, tx, env, conversationRef)
		if err != nil {
			return err
		}
		if !ok {
			return notFound
		}
		kinds, facts, err := conversationFactsOf(ctx, tx, env, key)
		if err != nil {
			return err
		}
		if len(facts.Turns) == 0 {
			return notFound
		}
		start, err := pageStart(facts.Turns, cursor)
		if err != nil {
			return err
		}
		out = turnPage(facts, kinds, start, limit)
		return nil
	})
	return out, err
}

// conversationFactsOf is the facts of one conversation with the kinds the environment computes.
func conversationFactsOf(ctx context.Context, tx db.TenantTx, env db.Environment, key string) (kindSet, conversationFacts, error) {
	kinds, err := loadKindSet(ctx, tx, env)
	if err != nil {
		return kindSet{}, conversationFacts{}, err
	}
	all, err := loadConversationFacts(ctx, tx, env, []string{key}, kinds)
	return kinds, all[key], err
}

// pageStart is the index of the turn after the cursor turn; 0 without a cursor.
func pageStart(turns []TurnView, cursor string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	for i, t := range turns {
		if t.Ref == cursor {
			return i + 1, nil
		}
	}
	return 0, apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{"cursor"}, Message: "Invalid cursor"}})
}

// turnPage is the page of limit turns from start.
func turnPage(facts conversationFacts, kinds kindSet, start, limit int) TurnPage {
	page := facts.Turns[start:min(start+limit, len(facts.Turns))]
	out := TurnPage{Items: make([]TurnSummary, len(page))}
	for n, t := range page {
		seq := start + n + 1
		out.Items[n] = turnSummaryOf(t, &seq, omissionCountsOf(kinds.Available, countsByKind(facts.Omissions[t.Ref])))
	}
	if len(page) > 0 && start+limit < len(facts.Turns) {
		last := page[len(page)-1].Ref
		out.NextCursor = &last
	}
	return out
}

// TurnNeighbours is up to radius turns before and after the turn, and the turn itself, in order, with their omissions by
// kind; NOT_FOUND when the environment has no such turn.
func (s *Service) TurnNeighbours(ctx context.Context, c tenant.Context, environmentID, turnRef string, radius int) (out []TurnSummary, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		open, err := loadTurn(ctx, tx, env, turnRef)
		if err != nil {
			return err
		}
		if open == nil {
			return apierr.New(apierr.NotFound, "Turn not found")
		}
		out = []TurnSummary{}
		if open.ConversationKey == nil {
			return nil
		}
		kinds, facts, err := conversationFactsOf(ctx, tx, env, *open.ConversationKey)
		if err != nil {
			return err
		}
		out = neighbourTurns(facts, kinds, open.Ref, radius)
		return nil
	})
	return out, err
}

// neighbourTurns is the turns within radius of the turn ref, and the turn itself, with their place in the conversation.
func neighbourTurns(facts conversationFacts, kinds kindSet, ref string, radius int) []TurnSummary {
	at := -1
	for i, t := range facts.Turns {
		if t.Ref == ref {
			at = i
			break
		}
	}
	out := []TurnSummary{}
	for n, t := range facts.Turns {
		if abs(n-at) <= radius {
			seq := n + 1
			out = append(out, turnSummaryOf(t, &seq, omissionCountsOf(kinds.Available, countsByKind(facts.Omissions[t.Ref]))))
		}
	}
	return out
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
