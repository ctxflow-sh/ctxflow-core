package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// The reads of the conversation and turn pages. Every read starts from a narrowed set: the candidate conversations of a
// page, the trace ids of a page, the spans of one call. The retention floor hides what was received before it.

// loadDetailTraces is the latest version of every span of these traces, labelled. Run it on a page that is already
// narrowed (traces by id, in batches of maxTracesPerLoad): it reads all the spans of each trace through
// span_identity_idx. A trace with no span is absent from the map.
func loadDetailTraces(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string) (map[string]*DetailTrace, error) {
	out := map[string]*DetailTrace{}
	seen := map[string]bool{}
	unique := make([]string, 0, len(traceIDs))
	for _, id := range traceIDs {
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	for start := 0; start < len(unique); start += maxTracesPerLoad {
		batch := unique[start:min(start+maxTracesPerLoad, len(unique))]
		rows, err := New(db.Q(tx)).DetailSpans(ctx, DetailSpansParams{
			TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceIds: batch, Floor: env.ReceivedFrom(),
		})
		if err != nil {
			return nil, fmt.Errorf("detail spans: %w", err)
		}
		grouped := map[string][]DetailSpan{}
		for _, r := range rows {
			grouped[r.TraceID] = append(grouped[r.TraceID], detailSpanOf(r))
		}
		for id, spans := range grouped {
			out[id] = newDetailTrace(env.EnvironmentID, id, spans)
		}
	}
	return out, nil
}

func detailSpanOf(r DetailSpansRow) DetailSpan {
	return DetailSpan{
		LabelSpan:   labelSpanOf(r),
		LlmProvider: r.LlmProvider, LlmTokensCacheRead: r.LlmTokensCacheRead, LlmTokensCacheWrite: r.LlmTokensCacheWrite,
		ID: r.ID, Seq: r.Seq, ReceivedAt: r.ReceivedAt, Name: r.Name, ServiceName: r.ServiceName,
		ConversationTitle: r.ConversationTitle, ToolName: r.ToolName, PipelineName: r.PipelineName, StepKind: r.StepKind,
		StepAttempt: r.StepAttempt, StepStatus: r.StepStatus, ToolSide: r.ToolSide, ToolRemote: r.ToolRemote,
		ToolStatus: r.ToolStatus, ToolServer: r.ToolServer, ToolDeclaredOp: r.ToolDeclaredOp, PairID: r.PairID,
		AppProtocol: r.AppProtocol, AppSide: r.AppSide, AppOperation: r.AppOperation, AppScheme: r.AppScheme, AppHost: r.AppHost,
		AppPort: r.AppPort, AppTarget: r.AppTarget, AppTargetTemplate: r.AppTargetTemplate, AppTemplateDerived: r.AppTemplateDerived,
		AppSystem: r.AppSystem, AppServer: r.AppServer, AppStatusCode: r.AppStatusCode, AppStatus: r.AppStatus,
		AppDeclaredOp: r.AppDeclaredOp, AppAccess: r.AppAccess, AppAccessBasis: r.AppAccessBasis, AppProtocolCall: r.AppProtocolCall,
		ObsKind: r.ObsKind, ObsDataSource: r.ObsDataSource,
		SelectionName: r.SelectionName, SelectionReason: r.SelectionReason, SelectionReceived: r.SelectionReceived,
		PromptName: r.PromptName, PromptVersion: r.PromptVersion,
	}
}

// loadItems is the first perCall items of each call by rank (the rest is cut in SQL, not read), by call span id.
func loadItems(ctx context.Context, tx db.TenantTx, env db.Environment, calls []*DetailSpan, perCall int) (map[string][]ItemRow, error) {
	out := map[string][]ItemRow{}
	if len(calls) == 0 {
		return out, nil
	}
	byRow := make(map[int64]string, len(calls))
	ids := make([]int64, 0, len(calls))
	for _, c := range calls {
		byRow[c.ID] = c.SpanID
		ids = append(ids, c.ID)
	}
	rows, err := New(db.Q(tx)).CallItems(ctx, CallItemsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, SpanIds: ids, PerCall: wire.Int32(perCall),
	})
	if err != nil {
		return nil, fmt.Errorf("call items: %w", err)
	}
	for _, r := range rows {
		spanID, ok := byRow[r.SpanID]
		if !ok {
			continue
		}
		declared := declaredOf(r.Declared)
		out[spanID] = append(out[spanID], ItemRow{
			CallSpanID: spanID, Rank: int(r.Rank), ItemRef: r.ItemRef, Score: r.Score, Kind: r.Kind, ContentHash: r.ContentHash,
			TextHash: r.TextHash, Declared: declared, Verifiable: r.Verifiable, Identified: r.Identified,
		})
	}
	return out, nil
}

// loadItemKeys is what the delivery rule reads of every item row of these spans, by span row id, in rank order.
func loadItemKeys(ctx context.Context, tx db.TenantTx, env db.Environment, spans []*DetailSpan) (map[int64][]deliveryRow, error) {
	out := map[int64][]deliveryRow{}
	if len(spans) == 0 {
		return out, nil
	}
	ids := make([]int64, len(spans))
	for i, s := range spans {
		ids[i] = s.ID
	}
	rows, err := New(db.Q(tx)).ItemKeys(ctx, ItemKeysParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, SpanIds: ids,
	})
	if err != nil {
		return nil, fmt.Errorf("item keys: %w", err)
	}
	for _, r := range rows {
		out[r.SpanID] = append(out[r.SpanID], deliveryRow{
			Key: itemKey{Kind: r.Kind, Ref: r.ItemRef}, Rank: int(r.Rank), TextHash: r.TextHash, Dropped: r.Dropped,
		})
	}
	return out, nil
}

// itemPosition is one item row: its span row id and its rank.
type itemPosition struct {
	SpanRowID int64
	Rank      int
}

// loadItemsAt is the item rows at these positions.
func loadItemsAt(ctx context.Context, tx db.TenantTx, env db.Environment, at []itemPosition) (map[itemPosition]ItemRow, error) {
	out := map[itemPosition]ItemRow{}
	if len(at) == 0 {
		return out, nil
	}
	ids, ranks := make([]int64, len(at)), make([]int32, len(at))
	for i, p := range at {
		ids[i], ranks[i] = p.SpanRowID, wire.Int32(p.Rank)
	}
	rows, err := New(db.Q(tx)).ItemsAt(ctx, ItemsAtParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, SpanIds: ids, Ranks: ranks,
	})
	if err != nil {
		return nil, fmt.Errorf("items at: %w", err)
	}
	for _, r := range rows {
		out[itemPosition{r.SpanID, int(r.Rank)}] = ItemRow{
			Rank: int(r.Rank), ItemRef: r.ItemRef, Score: r.Score, Kind: r.Kind, ContentHash: r.ContentHash,
			TextHash: r.TextHash, Declared: declaredOf(r.Declared), Verifiable: r.Verifiable, Identified: r.Identified,
		}
	}
	return out, nil
}

// declaredOf is the declared source attributes of an item; nil when it declared none.
func declaredOf(raw []byte) map[string]string {
	if len(raw) == 0 {
		return nil
	}
	var attrs map[string]json.RawMessage
	if err := json.Unmarshal(raw, &attrs); err != nil {
		return nil // a declared value that is no object is no declaration
	}
	out := make(map[string]string, len(attrs))
	for k, v := range attrs {
		var s string
		if json.Unmarshal(v, &s) == nil {
			out[k] = s
		}
	}
	return out
}

// candidate is a conversation of the filters: its key and when it was first and last seen.
type candidate struct {
	Key       string
	FirstSeen *time.Time
	LastSeen  *time.Time
}

// candidateFilters are the filters of the candidate conversations.
type candidateFilters struct {
	From, To time.Time
	Active   bool
	Agent    string
	User     string
	Document string
	// Keys, when not nil, keeps only these conversations.
	Keys []string
}

// timeOfValue is the time a timestamptz expression scanned into an interface holds; nil for NULL.
func timeOfValue(v any) *time.Time {
	if t, ok := v.(time.Time); ok {
		return &t
	}
	return nil
}

// loadCandidates is the next batch of candidate conversations after `after`, newest first start first.
func loadCandidates(ctx context.Context, tx db.TenantTx, env db.Environment, f candidateFilters, after *position, limit int) ([]candidate, error) {
	p := ConversationCandidatesParams{
		Active: f.Active, TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		HasFloor: env.Floor != nil, Floor: env.ReceivedFrom(),
		HasAgent: f.Agent != "", Agent: f.Agent, HasUser: f.User != "", EndUser: f.User, HasDocument: f.Document != "", Document: f.Document,
		FromAt: f.From, ToAt: f.To, MaxRows: wire.Int32(limit),
		Keys: f.Keys,
	}
	if after != nil {
		p.HasAfter, p.AfterFirst, p.AfterKey = true, after.First, after.Key
	}
	rows, err := New(db.Q(tx)).ConversationCandidates(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("conversation candidates: %w", err)
	}
	out := make([]candidate, len(rows))
	for i, r := range rows {
		out[i] = candidate{Key: r.ConversationKey, FirstSeen: timeOfValue(r.FirstSeen), LastSeen: timeOfValue(r.LastSeen)}
	}
	return out, nil
}

// loadPromptKeys is the conversations with a model call of [from, to) that used the prompt, among `among` when it is not
// nil. The calls give the traces and the spans of the traces give the keys, as a call may carry none. The result is never
// nil.
func loadPromptKeys(ctx context.Context, tx db.TenantTx, env db.Environment, f promptFilter, from, to time.Time, among []string) ([]string, error) {
	traces, err := New(db.Q(tx)).PromptTraces(ctx, PromptTracesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Floor: env.ReceivedFrom(),
		FromAt: from, ToAt: to, PromptName: f.Name, PromptVersion: f.Version,
	})
	if err != nil {
		return nil, fmt.Errorf("traces of a prompt: %w", err)
	}
	if len(traces) == 0 {
		return []string{}, nil
	}
	keys, err := loadKeysOfTraces(ctx, tx, env, traces)
	if err != nil {
		return nil, err
	}
	if among != nil {
		wanted := make(map[string]bool, len(among))
		for _, key := range among {
			wanted[key] = true
		}
		keys = slices.DeleteFunc(keys, func(key string) bool { return !wanted[key] })
	}
	return slicesx.NonNil(keys), nil
}

// loadKeysOfTraces is the conversation keys of the spans of the traces.
func loadKeysOfTraces(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string) ([]string, error) {
	keys, err := New(db.Q(tx)).TraceConversationKeys(ctx, TraceConversationKeysParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceIds: traceIDs, Floor: env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("conversations of traces: %w", err)
	}
	return keys, nil
}

// loadTracesOfKeys is the trace ids that carry each conversation key.
func loadTracesOfKeys(ctx context.Context, tx db.TenantTx, env db.Environment, keys []string) (map[string][]string, error) {
	out := map[string][]string{}
	if len(keys) == 0 {
		return out, nil
	}
	rows, err := New(db.Q(tx)).ConversationTraces(ctx, ConversationTracesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Keys: keys, Floor: env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("conversation traces: %w", err)
	}
	for _, r := range rows {
		out[r.ConversationKey] = append(out[r.ConversationKey], r.TraceID)
	}
	return out, nil
}

// findConversationKey is the conversation key of a ref when the environment has a span with that ref; ok is false
// otherwise.
func findConversationKey(ctx context.Context, tx db.TenantTx, env db.Environment, ref string) (key string, ok bool, err error) {
	key, err = New(db.Q(tx)).ResolveConversationRef(ctx, ResolveConversationRefParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Ref: ref, Floor: env.ReceivedFrom(),
	})
	if errors.Is(err, db.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("resolve conversation ref: %w", err)
	}
	return key, true, nil
}

// retrievesBatch is the candidate turn spans of one round of the agentRetrieves probe.
const retrievesBatch = 50

// loadAgentRetrieves is whether the agent has a retrieval call in any of its turns: a probe that stops at the first.
// The candidates (agent spans whose trace holds a retrieval call) are read in small keyset rounds and each round walks
// the parent chain of its own spans only, so a hit in the first round costs a handful of probes, not a walk over every
// turn of the agent. The answer is memoised for the read: the snapshot cannot change it.
func loadAgentRetrieves(ctx context.Context, tx db.TenantTx, env db.Environment, memo *retrievesMemo, agent string) (bool, error) {
	key := env.EnvironmentID + "\x00" + agent
	if memo != nil {
		if known, ok := memo.known[key]; ok {
			return known, nil
		}
	}
	found, err := probeAgentRetrieves(ctx, tx, env, agent)
	if err == nil && memo != nil {
		memo.known[key] = found
	}
	return found, err
}

func probeAgentRetrieves(ctx context.Context, tx db.TenantTx, env db.Environment, agent string) (bool, error) {
	after, afterAt := int64(0), time.Unix(0, 0).UTC()
	for {
		rows, err := New(db.Q(tx)).AgentRetrievesRound(ctx, AgentRetrievesRoundParams{
			ReceivedFloor: env.ReceivedFrom(),
			TenantID:      env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Agent: agent, AfterID: after, AfterAt: afterAt, BatchSize: retrievesBatch,
		})
		if err != nil {
			return false, fmt.Errorf("agent retrieves: %w", err)
		}
		for _, r := range rows {
			if r.IsTurn {
				return true, nil
			}
		}
		if len(rows) < retrievesBatch {
			return false, nil
		}
		after, afterAt = rows[len(rows)-1].ID, rows[len(rows)-1].ReceivedAt
	}
}

// loadAnyRetrieval is whether the environment has at least one retrieval call.
func loadAnyRetrieval(ctx context.Context, tx db.TenantTx, env db.Environment) (bool, error) {
	return db.Queried(ctx, "any retrieval", New(db.Q(tx)).AnyRetrievalCall, AnyRetrievalCallParams{
		ReceivedFloor: env.ReceivedFrom(),
		TenantID:      env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
	})
}

// loadAgentInWindow is whether the environment has a turn span of the agent received in the window.
func loadAgentInWindow(ctx context.Context, tx db.TenantTx, env db.Environment, agent string, from, to time.Time) (bool, error) {
	return db.Queried(ctx, "agent in window", New(db.Q(tx)).AgentInWindow, AgentInWindowParams{
		ReceivedFloor: env.ReceivedFrom(),
		TenantID:      env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FromAt: env.RaiseToFloor(from), ToAt: to, Agent: agent,
	})
}

func labelSpanOf(r DetailSpansRow) trace.LabelSpan {
	return trace.LabelSpan{
		TraceID: r.TraceID, SpanID: r.SpanID, ParentSpanID: r.ParentSpanID, StartedAt: r.StartedAt, EndedAt: r.EndedAt, Status: r.Status,
		ConversationKey: r.ConversationKey, EndUserRef: r.EndUserRef, PipelineRef: r.PipelineRef, StepName: r.StepName,
		TurnKind: r.TurnKind, ToolKind: r.ToolKind, AgentName: r.AgentName, AgentKey: r.AgentKey, LlmOperation: r.LlmOperation,
		LlmModel: r.LlmModel, LlmTokensIn: r.LlmTokensIn, LlmTokensOut: r.LlmTokensOut,
	}
}

// loadRecordArtifacts is the records each write span declared as written, by span row id.
func loadRecordArtifacts(ctx context.Context, tx db.TenantTx, env db.Environment, spanIDs []int64) (map[int64][]artifactRef, error) {
	out := map[int64][]artifactRef{}
	if len(spanIDs) == 0 {
		return out, nil
	}
	rows, err := New(db.Q(tx)).RecordArtifacts(ctx, RecordArtifactsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, SpanIds: spanIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("record artifacts: %w", err)
	}
	for _, r := range rows {
		out[r.SpanID] = append(out[r.SpanID], artifactRef{spanRowID: r.SpanID, ref: r.ArtifactRef, version: r.VersionLabel})
	}
	return out, nil
}

// chunkKey is the key of a chunk in the map of loadChunkOrdinals: its document and its item ref.
func chunkKey(sourceID, itemRef string) string { return sourceID + "\x00" + itemRef }

// loadChunkOrdinals is the number of each chunk in its document, by chunkKey.
func loadChunkOrdinals(ctx context.Context, tx db.TenantTx, env db.Environment, sourceIDs, itemRefs []string) (map[string]int, error) {
	out := map[string]int{}
	if len(sourceIDs) == 0 || len(itemRefs) == 0 {
		return out, nil
	}
	rows, err := New(db.Q(tx)).ChunkOrdinals(ctx, ChunkOrdinalsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, SourceIds: sourceIDs, ItemRefs: itemRefs,
		Floor: env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("chunk ordinals: %w", err)
	}
	for _, r := range rows {
		out[chunkKey(r.SourceID, r.ItemRef)] = int(r.Ordinal)
	}
	return out, nil
}

// loadRunName is the name a pipeline run declares; nil when it declares none.
func loadRunName(ctx context.Context, tx db.TenantTx, env db.Environment, runRef string) (*string, error) {
	name, err := New(db.Q(tx)).PipelineRunName(ctx, PipelineRunNameParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, PipelineRef: runRef, Floor: env.ReceivedFrom(),
	})
	if errors.Is(err, db.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("run name: %w", err)
	}
	return &name, nil
}
