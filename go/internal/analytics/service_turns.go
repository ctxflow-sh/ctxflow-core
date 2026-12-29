package analytics

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/modelprices"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// The conversation and turn pages: a conversation is the conversation label of the spans that carry its key, a turn is
// what the per-trace labelling finds.

// noRetrievalReason is why a kind that needs retrieval calls is unavailable when the environment has none.
const noRetrievalReason = "Needs retrieval calls: none recorded in this environment"

// omissionSpecs is what each kind needs: the signals, and whether it needs a retrieval call in the environment.
var omissionSpecs = map[string]struct {
	requires       []Signal
	needsRetrieval bool
}{
	"no_retrieval":     {[]Signal{SignalAgentTurns, SignalTools}, true},
	"tool_failed":      {[]Signal{SignalTools}, false},
	"retrieval_failed": {[]Signal{SignalAgentTurns}, false},
	"stale_context":    {[]Signal{SignalRetrievalIDs, SignalSourceReads}, false},
}

// kindSet is the kinds the environment can compute and those it cannot, with their reason.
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
	// Stale context needs nothing of the turn itself, so it alone asks no probe.
	if len(kinds.Available) > 1 || !kinds.Available["stale_context"] {
		if err := addOwnOmissions(ctx, tx, env, memo, views, kinds, out); err != nil {
			return nil, err
		}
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

// addOwnOmissions puts in out the omissions each turn holds by itself, only of the available kinds.
func addOwnOmissions(ctx context.Context, tx db.TenantTx, env db.Environment, memo *retrievesMemo, views []TurnView, kinds kindSet,
	out map[string][]Omission,
) error {
	retrieving, err := agentsRetrieving(ctx, tx, env, memo, views)
	if err != nil {
		return err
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
	return nil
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
// traces of all of them. memo is that of the read of the caller.
func loadConversationFacts(ctx context.Context, tx db.TenantTx, env db.Environment, memo *retrievesMemo, keys []string, kinds kindSet) (map[string]conversationFacts, error) {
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
	omissions, err := omissionsOfTurns(ctx, tx, env, memo, every, kinds)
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
	Prompt   promptFilter
	Active   bool
	Kind     string
	Score    scoring.Filter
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
	fn func(ctx context.Context, tx db.TenantTx, env db.Environment) (T, error),
) (T, error) {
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
		scope, err := s.scopeOfScores(ctx, tx, env, q.Score)
		if err != nil {
			return ConversationPage{}, err
		}
		book, err := s.book(ctx, tx, env)
		if err != nil {
			return ConversationPage{}, err
		}
		return listConversations(ctx, tx, env, q, book, scope, s.scoredKeys(tx, env, q.Score))
	})
}

// listConversations reads candidate batches of the filters and keeps the conversations whose turns pass them.
func listConversations(ctx context.Context, tx db.TenantTx, env db.Environment, q ConversationQuery, book modelprices.Book,
	scores conversationScope, scored scoredMatcher,
) (ConversationPage, error) {
	kinds, err := loadKindSet(ctx, tx, env)
	if err != nil {
		return ConversationPage{}, err
	}
	// A kind the environment cannot compute lists nothing: its rows would be false.
	unavailable := q.Kind != "" && !kinds.Available[q.Kind]
	// The prompt narrows to whole conversations, so their dates come from all their spans.
	if q.Prompt.Name != "" && !unavailable && !scores.empty() {
		if scores.keys, err = loadPromptKeys(ctx, tx, env, q.Prompt, q.From, q.To, scores.keys); err != nil {
			return ConversationPage{}, err
		}
	}
	if unavailable || scores.empty() {
		return ConversationPage{Items: []ConversationSummary{}, OmissionKindsUnavailable: kinds.Unavailable}, nil
	}
	scan := &conversationScan{
		tx: tx, env: env, q: q, kinds: kinds, book: book, firstText: map[string]string{}, items: []ConversationSummary{}, scored: scored,
		retrieves: newRetrievesMemo(),
		filters:   candidateFilters{From: q.From, To: q.To, Active: q.Active, Agent: q.Agent, User: q.User, Document: q.Document, Keys: scores.keys},
	}
	if q.Cursor != "" {
		p, err := decodePosition(q.Cursor)
		if err != nil {
			return ConversationPage{}, err
		}
		scan.after = &p
	}
	if err := scan.run(ctx); err != nil {
		return ConversationPage{}, err
	}
	page := scan.items[:min(len(scan.items), q.Limit)]
	var scanned *position
	if !scan.exhausted {
		scanned = scan.after
	}
	return ConversationPage{Items: page, after: positionsAfter(page, scan.firstText), traces: scan.traces[:len(page)], NextCursor: nextConversationCursor(len(scan.items) > q.Limit, page, scan.firstText, scanned), OmissionKindsUnavailable: kinds.Unavailable}, nil
}

// conversationScan is the state of a list read: candidates come in batches, and the ones whose turns pass the filters are kept.
type conversationScan struct {
	tx      db.TenantTx
	env     db.Environment
	q       ConversationQuery
	kinds   kindSet
	book    modelprices.Book
	filters candidateFilters
	after   *position
	items   []ConversationSummary
	// traces is the traces of the turns of each of items.
	traces [][]string
	// retrieves is what the scan already learned about the agents: every batch asks again.
	retrieves *retrievesMemo
	// firstText is the first start of each item as the database prints it: a cursor keeps its microseconds.
	firstText map[string]string
	exhausted bool
	// scored, when set, tells which candidates and turns pass the score filter.
	scored scoredMatcher
}

// run reads batches of candidates until the page is full, the candidates end or the batches are spent.
func (c *conversationScan) run(ctx context.Context) error {
	if c.scored != nil {
		return c.runScored(ctx)
	}
	for batch := 0; batch < 10 && len(c.items) <= c.q.Limit && !c.exhausted; batch++ {
		if err := c.next(ctx); err != nil {
			return err
		}
	}
	return nil
}

// next reads one batch of candidates and keeps those that pass the turn filters.
func (c *conversationScan) next(ctx context.Context) error {
	cands, err := loadCandidates(ctx, c.tx, c.env, c.filters, c.after, c.q.Limit+1)
	if err != nil {
		return err
	}
	c.exhausted = len(cands) < c.q.Limit+1
	return c.consider(ctx, cands, keysOf(cands), everyTurn)
}

// runScored is run with a score filter. The candidates are read once, at most maxScoreScanConversations of them, and
// only the ones with a matching trace are loaded, in batches: the request is bounded, and the cursor continues after the
// last candidate passed.
func (c *conversationScan) runScored(ctx context.Context) error {
	start := time.Now()
	cands, err := loadCandidates(ctx, c.tx, c.env, c.filters, c.after, maxScoreScanConversations)
	if err != nil {
		return err
	}
	read, loaded := 0, 0
	for batch := range slices.Chunk(cands, c.q.Limit+1) {
		keys, match, err := c.scored(ctx, keysOf(batch))
		if err != nil {
			return err
		}
		if err := c.consider(ctx, batch, keys, match); err != nil {
			return err
		}
		read, loaded = read+len(batch), loaded+len(keys)
		// A page with something stops after a round of candidates; an empty one goes on while the time budget allows.
		enough := len(c.items) > 0 && (loaded > c.q.Limit || read >= scoreScanConversations)
		if len(c.items) > c.q.Limit || enough || time.Since(start) >= scoring.EmptyPageBudget {
			break
		}
	}
	c.exhausted = read == len(cands) && len(cands) < maxScoreScanConversations
	return nil
}

func keysOf(cands []candidate) []string {
	keys := make([]string, len(cands))
	for i, cand := range cands {
		keys[i] = cand.Key
	}
	return keys
}

// consider loads the candidates of keys and moves the scan past the batch, keeping the ones that pass the turn filters.
func (c *conversationScan) consider(ctx context.Context, cands []candidate, keys []string, match func(TurnView) bool) error {
	var facts map[string]conversationFacts
	if len(keys) > 0 {
		var err error
		if facts, err = loadConversationFacts(ctx, c.tx, c.env, c.retrieves, keys, c.kinds); err != nil {
			return err
		}
	}
	for _, cand := range cands {
		// A candidate that was not loaded has no turns, so it only moves the scan.
		c.keep(cand, facts[cand.Key], match)
		if len(c.items) > c.q.Limit {
			break
		}
	}
	return nil
}

// keep moves the scan past the candidate and adds it to the items when its turns pass the filters.
func (c *conversationScan) keep(cand candidate, f conversationFacts, match func(TurnView) bool) {
	if cand.FirstSeen != nil {
		c.after = &position{First: *cand.FirstSeen, Key: cand.Key}
	}
	counts := f.counts()
	if !matchesTurnFilters(f, counts, c.q) || !anyTurn(f.Turns, match) {
		return
	}
	if cand.FirstSeen != nil {
		c.firstText[f.Key] = pgTime(*cand.FirstSeen)
	}
	c.items = append(c.items, conversationSummaryOf(c.env, cand, f, counts, c.kinds, c.book))
	c.traces = append(c.traces, traceIDsOf(f.Turns))
}

// traceIDsOf is the trace of each of the turns, in their order.
func traceIDsOf(turns []TurnView) []string {
	ids := make([]string, len(turns))
	for i, t := range turns {
		ids[i] = t.TraceID
	}
	return ids
}

// matchesTurnFilters is whether the turns of a candidate conversation satisfy the agent, user, prompt and kind filters.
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
	if q.Prompt.Name != "" && !anyTurn(f.Turns, func(t TurnView) bool { return q.Prompt.usedIn(t, q.From, q.To) }) {
		return false
	}
	return q.Kind == "" || counts[q.Kind] > 0
}

func anyTurn(turns []TurnView, f func(TurnView) bool) bool {
	return slices.ContainsFunc(turns, f)
}

func conversationSummaryOf(env db.Environment, cand candidate, f conversationFacts, counts map[string]int, kinds kindSet,
	book modelprices.Book,
) ConversationSummary {
	first := f.Turns[0]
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
		ID: ref, Ref: ref, Key: f.Key, Agent: agentRefOfTurn(first), PrincipalRef: firstEndUser(f.Turns),
		FirstSeen: at(cand.FirstSeen), LastSeen: at(cand.LastSeen), TurnCount: len(f.Turns), Topics: f.Topics, Title: f.Title,
		OmissionsByKind: omissionCountsOf(kinds.Available, counts), OmissionKindsUnavailable: kinds.Unavailable,
		Cost: costOfConversation(f.Turns, book),
	}
}

// firstEndUser is the end user of the first turn that names one; nil when none does.
func firstEndUser(turns []TurnView) *string {
	for _, t := range turns {
		if t.Turn.EndUser != nil {
			return t.Turn.EndUser
		}
	}
	return nil
}

// positionsAfter is, for each conversation of a page, the cursor that continues after it.
func positionsAfter(page []ConversationSummary, firstText map[string]string) []string {
	out := make([]string, len(page))
	for i, c := range page {
		if text, ok := firstText[c.Key]; ok {
			out[i] = encodeCursor(text, c.Key)
		}
	}
	return out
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

// turnRowOf is a turn as the lists show it, with its cost by the prices of book. seq is its 1-based place in its
// conversation.
func turnRowOf(v TurnView, seq *int, counts OmissionCounts, book modelprices.Book) TurnRow {
	return TurnRow{
		Cost: costOfTurn(v, book),
		ID:   v.Ref, Ref: v.Ref, ConversationRef: v.ConversationRef, Seq: seq, TraceID: v.TraceID,
		StartedAt: wire.ISOPtr(v.Turn.StartedAt), EndedAt: wire.ISOPtr(v.Turn.EndedAt), TokensIn: v.Turn.TokensIn, TokensOut: v.Turn.TokensOut,
		Model: v.Turn.Model, Status: shownStatus(&v.Turn.Status, v.Turn.EndedAt), OmissionsByKind: counts,
	}
}
