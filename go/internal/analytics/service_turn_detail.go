package analytics

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/modelprices"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

const (
	declaredSourceVersion = "ctxflow.source_version"
	declaredSourceHash    = "ctxflow.source_hash"
)

// ContextItemView is one item a tool call returned, with the facts the pages show of it.
type ContextItemView struct {
	Rank           int
	Kind           string
	Ref            string
	Score          *float64
	DeclaredSource map[string]string
	HasContentHash bool
	ChunkOrdinal   *int
	Version        *VersionFacts
	SourceTitle    *string
	Lineage        ItemLineage
	Delivery       itemDelivery
}

// ToolCallView is a tool call of the turn with its items and its activity.
type ToolCallView struct {
	ToolCall
	ContextItems          []ContextItemView
	ContextItemsTruncated bool
}

// TurnStepContext is the step a turn runs in.
type TurnStepContext struct {
	RunRef     *string
	RunName    *string
	StepName   string
	StepStatus string
	Attempt    *int32
}

// TurnDetail is one turn with its tool calls, items, omissions and conversation.
type TurnDetail struct {
	TurnRow
	Span            trace.SpanLink
	Step            *TurnStepContext
	Conversation    *ConversationContext
	ConversationKey *string
	Agent           *AgentRef
	PrincipalRef    *string
	Closed          bool
	ToolCalls       []ToolCallView
	OutsideTool     CallActivity
	ProtocolCalls   ProtocolCalls
	ModelTransport  []ModelTransport
	Prompts         []PromptUse
	Omissions       []Omission
	Unavailable     []UnavailableOmissionKind
	Scores          scoring.List
	Selections      []SelectionView
	// Delivered are the delivered items of a turn with selection steps. RetrievedItems and DeliveredItems count the
	// distinct items of the turn; RetrievedComplete is false when the first may fall short.
	Delivered         cappedList[ContextItemView]
	RetrievedItems    int
	DeliveredItems    int
	RetrievedComplete bool
}

// ReadTurn is one turn with its tool calls and the items they returned; NOT_FOUND when the environment has no such turn.
func (s *Service) ReadTurn(ctx context.Context, c tenant.Context, environmentID, turnRef string) (out TurnDetail, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		view, err := requireTurn(ctx, tx, env, turnRef)
		if err != nil {
			return err
		}
		book, err := s.book(ctx, tx, env)
		if err != nil {
			return err
		}
		if out, err = readTurnDetail(ctx, tx, env, *view, book); err != nil {
			return err
		}
		out.Scores, err = s.scores.TraceScores(ctx, tx, env, view.TraceID)
		return err
	})
	return out, err
}

func readTurnDetail(ctx context.Context, tx db.TenantTx, env db.Environment, view TurnView, book modelprices.Book) (TurnDetail, error) {
	kinds, err := loadKindSet(ctx, tx, env)
	if err != nil {
		return TurnDetail{}, err
	}
	in := turnCallInput{envID: env.EnvironmentID, trace: view.Trace, turnSpanID: view.SpanID, stepSpanRef: view.Turn.Step.Value}
	writeIDs := []int64{}
	for _, w := range in.recordWriteSpans() {
		writeIDs = append(writeIDs, w.ID)
	}
	if in.artifacts, err = loadRecordArtifacts(ctx, tx, env, writeIDs); err != nil {
		return TurnDetail{}, err
	}
	read := readTurnCalls(in)
	calls := make([]*DetailSpan, 0, len(read.Calls))
	for _, c := range read.Calls {
		calls = append(calls, view.Trace.ByID[c.ID])
	}
	items, err := loadItems(ctx, tx, env, calls, maxItemsPerCall+1)
	if err != nil {
		return TurnDetail{}, err
	}
	delivery, err := loadDelivery(ctx, tx, env, in, calls, items)
	if err != nil {
		return TurnDetail{}, err
	}
	facts, err := openTurnFacts(ctx, tx, env, view, kinds)
	if err != nil {
		return TurnDetail{}, err
	}
	omissions, err := omissionsOfOpenTurn(ctx, tx, env, view, facts, kinds)
	if err != nil {
		return TurnDetail{}, err
	}
	context := conversationContextOf(view, facts, kinds, book)
	step, err := stepContextOf(ctx, tx, env, view)
	if err != nil {
		return TurnDetail{}, err
	}
	views, err := turnItemViews(ctx, tx, env, view, read.Calls, items, delivery)
	if err != nil {
		return TurnDetail{}, err
	}
	toolCalls := make([]ToolCallView, len(read.Calls))
	for i, c := range read.Calls {
		shown := views.byCall[c.ID]
		if shown == nil {
			shown = []ContextItemView{}
		}
		toolCalls[i] = ToolCallView{ToolCall: c, ContextItems: shown, ContextItemsTruncated: len(items[c.ID]) > maxItemsPerCall}
	}
	var seq *int
	if context != nil {
		seq = &context.Position
	}
	detail := TurnDetail{
		TurnRow: turnRowOf(view, seq, omissionCountsOf(kinds.Available, countsByKind(omissions)), book),
		Span:    turnSpanLink(env.EnvironmentID, view), Step: step, Conversation: context,
		ConversationKey: view.ConversationKey, Agent: agentRefOfTurn(view), PrincipalRef: view.Turn.EndUser, Closed: view.Turn.EndedAt != nil,
		ToolCalls: toolCalls, OutsideTool: read.OutsideTool, ProtocolCalls: read.ProtocolCalls, ModelTransport: nonNilTransport(read.ModelTransport),
		Prompts:   promptsOfTurn(view.Trace, view.SpanID),
		Omissions: nonNilOmissions(omissions), Unavailable: kinds.Unavailable, Selections: views.selections,
		Delivered: views.delivered, RetrievedItems: delivery.result.Retrieved, DeliveredItems: len(delivery.result.Delivered),
		RetrievedComplete: delivery.result.Complete,
	}
	return detail, nil
}

func nonNilTransport(m []ModelTransport) []ModelTransport {
	if m == nil {
		return []ModelTransport{}
	}
	return m
}

func nonNilOmissions(o []Omission) []Omission {
	if o == nil {
		return []Omission{}
	}
	return o
}

// openTurnFacts is the facts of the conversation of the turn; nil when it names none.
func openTurnFacts(ctx context.Context, tx db.TenantTx, env db.Environment, open TurnView, kinds kindSet) (*conversationFacts, error) {
	if open.ConversationKey == nil {
		return nil, nil
	}
	all, err := loadConversationFacts(ctx, tx, env, newRetrievesMemo(), []string{*open.ConversationKey}, kinds)
	if err != nil {
		return nil, err
	}
	facts, ok := all[*open.ConversationKey]
	if !ok {
		return nil, nil
	}
	return &facts, nil
}

// omissionsOfOpenTurn is the omissions of the turn: those its conversation already has, else computed for it alone.
// It is computed alone too when another trace of the conversation repeats a span id of its calls: the items of the
// conversation are read by span id, so there they hold those of both calls.
func omissionsOfOpenTurn(ctx context.Context, tx db.TenantTx, env db.Environment, open TurnView, facts *conversationFacts, kinds kindSet) ([]Omission, error) {
	if facts != nil && slices.ContainsFunc(facts.Turns, func(t TurnView) bool { return t.Ref == open.Ref }) &&
		!sharesCallSpanID(open, facts.Turns) {
		return facts.Omissions[open.Ref], nil
	}
	omissions, err := omissionsOfTurns(ctx, tx, env, newRetrievesMemo(), []TurnView{open}, kinds)
	if err != nil {
		return nil, err
	}
	return omissions[open.Ref], nil
}

// sharesCallSpanID is whether a call of a turn in another trace has the span id of a call of the open turn.
func sharesCallSpanID(open TurnView, turns []TurnView) bool {
	mine := map[string]bool{}
	for _, c := range callsOfTurn(open.Trace, open.SpanID) {
		mine[c.SpanID] = true
	}
	return slices.ContainsFunc(turns, func(t TurnView) bool {
		return t.TraceID != open.TraceID && slices.ContainsFunc(callsOfTurn(t.Trace, t.SpanID), func(c *DetailSpan) bool {
			return mine[c.SpanID]
		})
	})
}

// conversationContextOf is where the turn sits in its conversation; nil when it names none.
func conversationContextOf(open TurnView, facts *conversationFacts, kinds kindSet, book modelprices.Book) *ConversationContext {
	if facts == nil {
		return nil
	}
	at := -1
	for i, t := range facts.Turns {
		if t.Ref == open.Ref {
			at = i
		}
	}
	first, last := turnBounds(facts.Turns)
	out := &ConversationContext{
		TurnCount: len(facts.Turns), Position: at + 1, Topics: facts.Topics, Title: facts.Title,
		OmissionsByKind: omissionCountsOf(kinds.Available, facts.counts()),
		Cost:            costOfConversation(facts.Turns, book),
		StartedAt:       isoOfMs(first), EndedAt: isoOfMs(last), FirstSeen: isoMillisOf(open.Turn.StartedAt, first),
	}
	if at > 0 {
		out.PrevTurnRef = &facts.Turns[at-1].Ref
	}
	if at >= 0 && at+1 < len(facts.Turns) {
		out.NextTurnRef = &facts.Turns[at+1].Ref
	}
	return out
}

// turnBounds is the first start and the last end among the turns, in milliseconds; nil when none has one.
func turnBounds(turns []TurnView) (first, last *int64) {
	for _, t := range turns {
		if st := msOf(t.Turn.StartedAt); st != nil && (first == nil || *st < *first) {
			first = st
		}
		if en := msOf(t.Turn.EndedAt); en != nil && (last == nil || *en > *last) {
			last = en
		}
	}
	return first, last
}

// stepContextOf is the step the turn runs in, with its run; nil for a turn outside any step.
func stepContextOf(ctx context.Context, tx db.TenantTx, env db.Environment, view TurnView) (*TurnStepContext, error) {
	if view.Turn.Step.Value == nil {
		return nil, nil
	}
	st := view.Trace.ByID[*view.Turn.Step.Value]
	if st == nil {
		return nil, nil
	}
	runRef := view.Trace.Labels.Spans[st.SpanID].Run.Value
	if runRef == nil {
		runRef = st.PipelineRef
	}
	out := &TurnStepContext{RunRef: runRef, StepName: st.Name, StepStatus: "ok", Attempt: st.StepAttempt}
	if st.StepName != nil {
		out.StepName = *st.StepName
	}
	if st.Status == "error" {
		out.StepStatus = "failed"
	}
	if runRef != nil {
		name, err := loadRunName(ctx, tx, env, *runRef)
		if err != nil {
			return nil, err
		}
		out.RunName = name
	}
	return out, nil
}

// flatItem is an item with the call that returned it.
type flatItem struct {
	call ToolCall
	row  ItemRow
}

// itemFacts are the facts the items of a turn are shown with.
type itemFacts struct {
	docVersions, recVersions map[string]map[string]VersionFacts
	titles                   map[string]string
	ordinals                 map[string]int
}

// shownItems are the first maxItemsPerCall items of each call, call by call.
func shownItems(calls []ToolCall, items map[string][]ItemRow) []flatItem {
	var flat []flatItem
	for _, c := range calls {
		rows := items[c.ID]
		for _, r := range rows[:min(len(rows), maxItemsPerCall)] {
			flat = append(flat, flatItem{c, r})
		}
	}
	return flat
}

// loadItemFacts reads the titles, version series and chunk numbers of the sources of the items.
func loadItemFacts(ctx context.Context, tx db.TenantTx, env db.Environment, flat []flatItem) (itemFacts, error) {
	var documents, records, titled, chunkSources, chunkRefs []string
	for _, f := range flat {
		id := f.row.Declared[declaredSourceID]
		if id == "" {
			continue
		}
		titled = append(titled, id)
		if f.row.Kind == "record" {
			records = append(records, id)
		} else {
			documents = append(documents, id)
		}
		if f.row.Kind == "chunk" && f.row.Identified {
			chunkSources = append(chunkSources, id)
			chunkRefs = append(chunkRefs, f.row.ItemRef)
		}
	}
	var out itemFacts
	var err error
	if out.docVersions, err = loadSourceVersions(ctx, tx, env, uniqueStrings(documents), "document"); err != nil {
		return out, err
	}
	if out.recVersions, err = loadSourceVersions(ctx, tx, env, uniqueStrings(records), "record"); err != nil {
		return out, err
	}
	if out.titles, err = loadSourceTitles(ctx, tx, env, uniqueStrings(titled)); err != nil {
		return out, err
	}
	out.ordinals, err = loadChunkOrdinals(ctx, tx, env, uniqueStrings(chunkSources), uniqueStrings(chunkRefs))
	return out, err
}

// shownLineageItem is a shown item as the lineage engine takes it: its retrieval time is the call start, else the turn start.
func shownLineageItem(view TurnView, f flatItem) LineageItem {
	row := f.row
	item := LineageItem{Kind: row.Kind, ItemRef: row.ItemRef, Verifiable: row.Verifiable, Declared: row.Declared}
	if t := itemTime(view, f.call); t != nil {
		us := t.UnixMicro()
		item.T = &us
	}
	_, item.TOrigin = lineageTime(view, f.call)
	return item
}

// itemViewOf is one item with its title, version, number and lineage.
func itemViewOf(f flatItem, facts itemFacts, item LineageItem, ev EvaluatedItem) ContextItemView {
	row := f.row
	id := row.Declared[declaredSourceID]
	series := facts.docVersions[id]
	if row.Kind == "record" {
		series = facts.recVersions[id]
	}
	versionOf := func(key *string) *VersionFacts {
		if key == nil || id == "" {
			return nil
		}
		if vf, ok := series[*key]; ok {
			return &vf
		}
		return nil
	}
	v := ContextItemView{
		Rank: row.Rank, Kind: row.Kind, Ref: row.ItemRef, Score: row.Score, DeclaredSource: row.Declared, HasContentHash: row.ContentHash != nil,
	}
	v.Version = versionOf(versionKey(nonEmpty(row.Declared[declaredSourceVersion]), nonEmpty(row.Declared[declaredSourceHash])))
	if t, ok := facts.titles[id]; ok && id != "" {
		v.SourceTitle = &t
	}
	if n, ok := facts.ordinals[chunkKey(id, row.ItemRef)]; ok && row.Kind == "chunk" && row.Identified {
		v.ChunkOrdinal = &n
	}
	v.Lineage = itemLineageOf(item, ev, versionOf, id != "")
	return v
}

// viewsOfItems are these items with their titles, versions, numbers, lineage and delivery, in the order given.
func viewsOfItems(ctx context.Context, tx db.TenantTx, env db.Environment, view TurnView, flat []flatItem, delivery deliveryResult) ([]ContextItemView, error) {
	facts, err := loadItemFacts(ctx, tx, env, flat)
	if err != nil {
		return nil, err
	}
	lineage := make([]LineageItem, len(flat))
	for i, f := range flat {
		lineage[i] = shownLineageItem(view, f)
	}
	evaluated, err := evaluateItems(ctx, tx, env, lineage)
	if err != nil {
		return nil, err
	}
	out := make([]ContextItemView, len(flat))
	for i, f := range flat {
		out[i] = itemViewOf(f, facts, lineage[i], evaluated[i])
		out[i].Delivery = delivery.of(itemKey{Kind: f.row.Kind, Ref: f.row.ItemRef})
	}
	return out, nil
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

func isoOfMs(ms *int64) *string {
	if ms == nil {
		return nil
	}
	s := wire.ISO(time.UnixMilli(*ms))
	return &s
}

// isoMillisOf is the time of the turn start, else the first start of the conversation, else the epoch.
func isoMillisOf(start *time.Time, first *int64) string {
	if start != nil {
		return wire.ISO(*start)
	}
	if first != nil {
		return wire.ISO(time.UnixMilli(*first))
	}
	return wire.ISO(time.UnixMilli(0))
}

// itemTime is the instant of a retrieval: the start of the call, else the start of the turn; nil when neither exists.
func itemTime(view TurnView, call ToolCall) *time.Time {
	if s := view.Trace.ByID[call.ID]; s != nil && s.StartedAt != nil {
		return s.StartedAt
	}
	return view.Turn.StartedAt
}

func lineageTime(view TurnView, call ToolCall) (t, origin *string) {
	if s := view.Trace.ByID[call.ID]; s != nil && s.StartedAt != nil {
		o := "tool_call"
		return isoPtr(s.StartedAt), &o
	}
	if view.Turn.StartedAt != nil {
		o := "turn"
		return isoPtr(view.Turn.StartedAt), &o
	}
	return nil, nil
}
