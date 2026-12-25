package analytics

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// ConversationSummaryBody is a conversation as the list shows it on the wire.
type ConversationSummaryBody struct {
	ID                       string                    `json:"id"`
	Ref                      string                    `json:"ref"`
	Key                      string                    `json:"key"`
	Agent                    api.Nullable[AgentRef]    `json:"agent"`
	PrincipalRef             *string                   `json:"principalRef" nullable:"true"`
	FirstSeen                string                    `json:"firstSeen" format:"date-time"`
	LastSeen                 string                    `json:"lastSeen" format:"date-time"`
	TurnCount                int                       `json:"turnCount"`
	Topics                   ConversationTopics        `json:"topics"`
	Title                    *string                   `json:"title" nullable:"true"`
	OmissionsByKind          OmissionCounts            `json:"omissionsByKind"`
	OmissionKindsUnavailable []UnavailableOmissionKind `json:"omissionKindsUnavailable"`
	Cost                     api.Nullable[Cost]        `json:"cost" doc:"Every turn of the conversation; null when no turn has a cost."`
}

// ConversationPageBody is one page of conversations on the wire.
type ConversationPageBody struct {
	Items                    []ConversationSummaryBody `json:"items"`
	NextCursor               *string                   `json:"nextCursor" nullable:"true" minLength:"1"`
	OmissionKindsUnavailable []UnavailableOmissionKind `json:"omissionKindsUnavailable"`
}

func conversationPageBody(p ConversationPage) ConversationPageBody {
	items := make([]ConversationSummaryBody, len(p.Items))
	for i, c := range p.Items {
		items[i] = ConversationSummaryBody{
			ID: c.ID, Ref: c.Ref, Key: c.Key, Agent: nullableOf(c.Agent), PrincipalRef: c.PrincipalRef, FirstSeen: c.FirstSeen,
			LastSeen: c.LastSeen, TurnCount: c.TurnCount, Topics: c.Topics, Title: c.Title, OmissionsByKind: c.OmissionsByKind,
			OmissionKindsUnavailable: c.OmissionKindsUnavailable, Cost: costBody(c.Cost),
		}
	}
	return ConversationPageBody{Items: items, NextCursor: p.NextCursor, OmissionKindsUnavailable: p.OmissionKindsUnavailable}
}

// OmissionBody is an omission of a turn on the wire.
type OmissionBody struct {
	TurnRef         string       `json:"turnRef"`
	ConversationRef *string      `json:"conversationRef" nullable:"true"`
	AgentID         *string      `json:"agentId" nullable:"true"`
	OccurredAt      string       `json:"occurredAt" format:"date-time"`
	Kind            string       `json:"kind" enum:"no_retrieval,tool_failed,retrieval_failed,stale_context"`
	Subject         string       `json:"subject"`
	ReasonCode      string       `json:"reasonCode"`
	Reason          string       `json:"reason"`
	Confidence      string       `json:"confidence" enum:"high,low"`
	Evidence        EvidenceBody `json:"evidence"`
}

// EvidenceBody is what proves an omission.
type EvidenceBody struct {
	ToolCallIDs     []string `json:"toolCallIds"`
	ContextItemRefs []string `json:"contextItemRefs"`
	EvidenceIDs     []int64  `json:"evidenceIds"`
}

// StepSummaryBody is a step span as the turn shows it.
type StepSummaryBody struct {
	Span       trace.SpanLink `json:"span"`
	Name       string         `json:"name"`
	Status     string         `json:"status" enum:"ok,failed"`
	Attempt    *int32         `json:"attempt" nullable:"true"`
	StartedAt  string         `json:"startedAt" format:"date-time"`
	DurationMs *int64         `json:"durationMs" nullable:"true"`
}

// WriteStepBody is a step in the chain of a record write.
type WriteStepBody struct {
	StepSummaryBody
	Relation string `json:"relation" enum:"around,inside"`
	Depth    int    `json:"depth"`
}

// RecordWriteBody is a record a write declared as written.
type RecordWriteBody struct {
	SourceID   string                        `json:"sourceId"`
	Source     string                        `json:"source"`
	ID         string                        `json:"id"`
	Version    *string                       `json:"version" nullable:"true"`
	Writer     string                        `json:"writer"`
	ObservedAt string                        `json:"observedAt" format:"date-time"`
	Span       api.Nullable[trace.SpanLink]  `json:"span"`
	Write      api.Nullable[StepSummaryBody] `json:"write"`
	Steps      []WriteStepBody               `json:"steps"`
}

// CallActivityBody is what a tool call, or "outside a tool", did.
type CallActivityBody struct {
	Operations []OperationView   `json:"operations"`
	Writes     []RecordWriteBody `json:"writes"`
	Transport  []OperationView   `json:"transport"`
}

// PublishedBody is what the deciding source published at the time of the retrieval.
type PublishedBody struct {
	SourceName   *string                    `json:"sourceName" nullable:"true"`
	Hash         *string                    `json:"hash" nullable:"true"`
	Version      *string                    `json:"version" nullable:"true"`
	VersionFacts api.Nullable[VersionFacts] `json:"versionFacts"`
	Level        *string                    `json:"level" nullable:"true" enum:"versions-only,content-hashes"`
}

// LatestSourceBody is the state of the source now.
type LatestSourceBody struct {
	Version      *string                    `json:"version" nullable:"true"`
	VersionFacts api.Nullable[VersionFacts] `json:"versionFacts"`
	Hash         *string                    `json:"hash" nullable:"true"`
	ObservedAt   string                     `json:"observedAt" format:"date-time"`
	Deleted      bool                       `json:"deleted"`
	Level        string                     `json:"level" enum:"versions-only,content-hashes"`
}

// ItemLineageBody is the lineage of one retrieved item.
type ItemLineageBody struct {
	T                  *string                        `json:"t" nullable:"true" format:"date-time"`
	TOrigin            *string                        `json:"tOrigin" nullable:"true" enum:"tool_call,turn"`
	Validity           string                         `json:"validity" enum:"valid,not_valid,unknown,ambiguous"`
	ValidityReasonCode string                         `json:"validityReasonCode" enum:"in_interval,deleted_before_t,not_indexed_yet,never_observed,no_index_signal,not_a_chunk,no_retrieval_time,within_poll_window,resync_gap,multiple_indexes,not_verifiable,content_mismatch,hash_ambiguous"`
	ValidityReason     string                         `json:"validityReason"`
	ValidityUnlockedBy *string                        `json:"validityUnlockedBy" nullable:"true"`
	SourceState        string                         `json:"sourceState" enum:"current,stale,unknown,ambiguous"`
	SourceReasonCode   string                         `json:"sourceReasonCode" enum:"source_deleted,chunk_deleted,hash_mismatch,hash_match,version_mismatch,version_match,not_verifiable,content_mismatch,hash_ambiguous,within_poll_window,resync_gap,multiple_sources,multiple_indexes,no_source_id,no_item_hash,source_not_observed,source_level_versions_only,no_published_hash,no_source_signal,no_retrieval_time"`
	SourceReason       string                         `json:"sourceReason"`
	SourceUnlockedBy   *string                        `json:"sourceUnlockedBy" nullable:"true"`
	Published          PublishedBody                  `json:"published"`
	HashOrigin         *string                        `json:"hashOrigin" nullable:"true" enum:"span,index"`
	VersionsLookedUp   bool                           `json:"versionsLookedUp"`
	Latest             api.Nullable[LatestSourceBody] `json:"latest"`
	Confidence         string                         `json:"confidence" enum:"verified,observed,unresolved"`
	IndexNames         []string                       `json:"indexNames"`
	IndexEventIDs      []int64                        `json:"indexEventIds"`
	SourceEventIDs     []int64                        `json:"sourceEventIds"`
	EvidenceIDs        []int64                        `json:"evidenceIds"`
}

// DeliveryBody says whether an item came out at the end of the turn.
type DeliveryBody struct {
	State string `json:"state" enum:"delivered,discarded" doc:"delivered: the turn has an output holding the item that no later selection step of the turn received. discarded: selection steps of the turn received every one and did not pass it on. It does not say what the model did with the item, or whether it is in the prompt. Known limits: a branch keeps its items as delivered when the step that merges it receives nothing only that branch supplies; two reranks run one after the other on searches that had both ended are read as a series; a load by id of the same items between a rerank and a later step leaves the rerank output of them delivered; and a step whose parent is a search, started within 1 ms of the end of that search, is read as nested in it."`
	By    string `json:"by,omitempty" doc:"Span id of the last selection step that received a discarded item; it is one of selections."`
	Basis string `json:"basis,omitempty" enum:"declared,inferred" doc:"Whether that step declared what it received, or it was inferred from what it kept."`
}

// ContextItemBody is an item a tool call returned, or a selection step left out.
type ContextItemBody struct {
	Rank           int                        `json:"rank"`
	Kind           string                     `json:"kind"`
	Ref            string                     `json:"ref"`
	Score          *float64                   `json:"score" nullable:"true"`
	DeclaredSource map[string]string          `json:"declaredSource" nullable:"true"`
	HasContentHash bool                       `json:"hasContentHash"`
	ChunkOrdinal   *int                       `json:"chunkOrdinal" nullable:"true"`
	Version        api.Nullable[VersionFacts] `json:"version"`
	SourceTitle    *string                    `json:"sourceTitle" nullable:"true"`
	Lineage        ItemLineageBody            `json:"lineage"`
	Delivery       DeliveryBody               `json:"delivery"`
}

// SelectionBody is one selection step (a rerank or a select) of a turn.
type SelectionBody struct {
	ID                     string            `json:"id" doc:"Span id of the step."`
	Span                   trace.SpanLink    `json:"span"`
	Name                   string            `json:"name"`
	Kind                   string            `json:"kind" enum:"rerank,select"`
	Reason                 *string           `json:"reason" nullable:"true"`
	Status                 *string           `json:"status" nullable:"true"`
	Basis                  string            `json:"basis" enum:"declared,inferred,unknown" doc:"How what the step received is known. declared: it said it. inferred: worked out from what it kept, for at least one earlier output. unknown: it failed, did not say what it kept, or did not say what it received and no earlier output shares an item with what it kept; it leaves nothing out. An item in the discarded list of a step can still be delivered through another output."`
	Received               *int32            `json:"received" nullable:"true" doc:"Distinct items the step said it received."`
	Kept                   int               `json:"kept" doc:"Distinct items the step passed on; they are the context items of its tool call."`
	Discarded              []ContextItemBody `json:"discarded" doc:"Items the step received and did not pass on. A discarded entry of a step can still be delivered through another output: its delivery says so."`
	DiscardedTruncated     bool              `json:"discardedTruncated"`
	UnsureOrigins          []string          `json:"unsureOrigins" doc:"Span ids of earlier outputs that an inferred step is not known to have received: they share no item with what it kept, or other later outputs explain the ones they share."`
	UnsureOriginsTruncated bool              `json:"unsureOriginsTruncated"`
}

// ToolCallBody is a tool call of the turn on the wire.
type ToolCallBody struct {
	ID                    string            `json:"id"`
	SpanRef               string            `json:"spanRef"`
	Span                  trace.SpanLink    `json:"span"`
	ToolName              string            `json:"toolName"`
	Side                  string            `json:"side"`
	Kind                  *string           `json:"kind" nullable:"true"`
	Tool                  bool              `json:"tool"`
	Status                *string           `json:"status" nullable:"true"`
	PairID                *string           `json:"pairId" nullable:"true"`
	CallKey               string            `json:"callKey"`
	Remote                bool              `json:"remote"`
	StartedAt             *string           `json:"startedAt" nullable:"true" format:"date-time"`
	EndedAt               *string           `json:"endedAt" nullable:"true" format:"date-time"`
	ContextItems          []ContextItemBody `json:"contextItems"`
	ContextItemsTruncated bool              `json:"contextItemsTruncated"`
	ServerName            *string           `json:"serverName" nullable:"true"`
	Access                string            `json:"access" enum:"read,write,unknown"`
	DeclaredOperation     *string           `json:"declaredOperation" nullable:"true" enum:"read,write,update,delete"`
	DeclaredMismatch      bool              `json:"declaredMismatch"`
	Activity              CallActivityBody  `json:"activity"`
}

// ProtocolCallsBody is the MCP protocol calls of the turn.
type ProtocolCallsBody struct {
	Count      int             `json:"count"`
	Methods    []string        `json:"methods"`
	Operations []OperationView `json:"operations"`
}

// StepContextBody is the step a turn runs in.
type StepContextBody struct {
	RunRef     *string `json:"runRef" nullable:"true"`
	RunName    *string `json:"runName" nullable:"true"`
	StepName   string  `json:"stepName"`
	StepStatus string  `json:"stepStatus" enum:"ok,failed"`
	Attempt    *int32  `json:"attempt" nullable:"true"`
}

// ConversationContextBody is where a turn sits in its conversation.
type ConversationContextBody struct {
	TurnCount       int                `json:"turnCount"`
	Position        int                `json:"position"`
	PrevTurnRef     *string            `json:"prevTurnRef" nullable:"true"`
	NextTurnRef     *string            `json:"nextTurnRef" nullable:"true"`
	StartedAt       *string            `json:"startedAt" nullable:"true" format:"date-time"`
	EndedAt         *string            `json:"endedAt" nullable:"true" format:"date-time"`
	FirstSeen       string             `json:"firstSeen" format:"date-time"`
	Topics          ConversationTopics `json:"topics"`
	Title           *string            `json:"title" nullable:"true"`
	OmissionsByKind OmissionCounts     `json:"omissionsByKind"`
	Cost            api.Nullable[Cost] `json:"cost" doc:"Every turn of the conversation; null when no turn has a cost."`
}

// TurnDetailBody is one turn with its tool calls, items and omissions.
type TurnDetailBody struct {
	TurnFields
	Cost                api.Nullable[CostDetail]              `json:"cost"`
	Span                trace.SpanLink                        `json:"span"`
	Step                api.Nullable[StepContextBody]         `json:"step"`
	Conversation        api.Nullable[ConversationContextBody] `json:"conversation"`
	ConversationKey     *string                               `json:"conversationKey" nullable:"true"`
	Agent               api.Nullable[AgentRef]                `json:"agent"`
	PrincipalRef        *string                               `json:"principalRef" nullable:"true"`
	Closed              bool                                  `json:"closed"`
	ToolCalls           []ToolCallBody                        `json:"toolCalls"`
	OutsideTool         CallActivityBody                      `json:"outsideTool"`
	ProtocolCalls       ProtocolCallsBody                     `json:"protocolCalls"`
	ModelTransport      []ModelTransport                      `json:"modelTransport"`
	Prompts             []PromptUse                           `json:"prompts" nullable:"false" doc:"The prompts the model calls of the turn used, each name and version once, in the order of first use; empty when no call names one."`
	Omissions           []OmissionBody                        `json:"omissions"`
	UnavailableOmission []UnavailableOmissionKind             `json:"unavailableOmissions"`
	// Scores are the current scores of the trace of the turn, newest first.
	Scores []scoring.ScoreBody `json:"scores" nullable:"false"`
	// ScoresTruncated is true when the trace has more scores than the ones listed.
	ScoresTruncated    bool              `json:"scoresTruncated"`
	Selections         []SelectionBody   `json:"selections" doc:"The selection steps of the turn, in the order in which they are applied: a step comes after the ones whose output it could receive, so of two nested steps the inner one is first. Start times alone do not give this order."`
	Delivered          []ContextItemBody `json:"delivered" doc:"The delivered items of a turn with selection steps, each once, under its ref (the id, when another item of the turn gives it for the same text), in the order of the output that last passed them on; at most 200. Each is described as the last retrieval or read that returned it did, else as the step that passed it on did. The items of a failed step are neither counted nor listed, whatever their delivery says in its own context items; neither is an item with no id and no text hash, which cannot be identified. Empty when the turn has no selection steps: every context item is delivered then."`
	DeliveredTruncated bool              `json:"deliveredTruncated"`
	RetrievedItems     int               `json:"retrievedItems" doc:"Distinct items that any retrieval, read or selection step of the turn held: returned, received or passed on. A failed step adds none. An item with no id and no text hash cannot be identified and is not counted."`
	DeliveredItems     int               `json:"deliveredItems" doc:"How many of retrievedItems are delivered: an output of the turn passed them on and they were not left out afterwards. With selection steps, the length of delivered when it is not truncated."`
	RetrievedComplete  bool              `json:"retrievedComplete" doc:"False when there may have been more items than retrievedItems counts: a selection step of the turn does not say what it kept, or nothing says all it received (its basis is unknown), or an inferred step passed on an item that no earlier output returned. A failed step does not make it false, and neither does an item that cannot be identified."`
}

func stepBodyOf(s StepSummary) StepSummaryBody {
	return StepSummaryBody(s)
}

func activityBodyOf(a CallActivity) CallActivityBody {
	out := CallActivityBody{Operations: a.Operations, Transport: a.Transport, Writes: make([]RecordWriteBody, len(a.Writes))}
	for i, w := range a.Writes {
		b := RecordWriteBody{
			SourceID: w.SourceID, Source: w.Source, ID: w.ID, Version: w.Version, Writer: w.Writer, ObservedAt: w.ObservedAt,
			Span: nullableOf(w.Span), Steps: make([]WriteStepBody, len(w.Steps)),
		}
		if w.Write != nil {
			b.Write = api.Some(stepBodyOf(*w.Write))
		}
		for j, s := range w.Steps {
			b.Steps[j] = WriteStepBody{StepSummaryBody: stepBodyOf(s.StepSummary), Relation: s.Relation, Depth: s.Depth}
		}
		out.Writes[i] = b
	}
	return out
}

func lineageBodyOf(l ItemLineage) ItemLineageBody {
	return ItemLineageBody{
		T: l.T, TOrigin: l.TOrigin, Validity: l.Validity, ValidityReasonCode: l.ValidityReasonCode, ValidityReason: l.ValidityReason,
		ValidityUnlockedBy: l.ValidityUnlockedBy, SourceState: l.SourceState, SourceReasonCode: l.SourceReasonCode,
		SourceReason: l.SourceReason, SourceUnlockedBy: l.SourceUnlockedBy,
		Published: PublishedBody{
			SourceName: l.Published.SourceName, Hash: l.Published.Hash, Version: l.Published.Version,
			VersionFacts: nullableOf(l.Published.VersionFacts), Level: l.Published.Level,
		},
		HashOrigin: l.HashOrigin, VersionsLookedUp: l.VersionsLookedUp, Latest: latestBodyOf(l.Latest), Confidence: l.Confidence, IndexNames: l.IndexNames,
		IndexEventIDs: l.IndexEventIDs, SourceEventIDs: l.SourceEventIDs, EvidenceIDs: l.EvidenceIDs,
	}
}

func contextItemBodies(views []ContextItemView) []ContextItemBody {
	items := make([]ContextItemBody, len(views))
	for i, it := range views {
		items[i] = ContextItemBody{
			Rank: it.Rank, Kind: it.Kind, Ref: it.Ref, Score: it.Score, DeclaredSource: it.DeclaredSource, HasContentHash: it.HasContentHash,
			ChunkOrdinal: it.ChunkOrdinal, Version: nullableOf(it.Version), SourceTitle: it.SourceTitle, Lineage: lineageBodyOf(it.Lineage),
			Delivery: DeliveryBody{State: it.Delivery.State, By: it.Delivery.By, Basis: it.Delivery.Basis},
		}
	}
	return items
}

func toolCallBodyOf(c ToolCallView) ToolCallBody {
	return ToolCallBody{
		ID: c.ID, SpanRef: c.SpanRef, Span: c.Span, ToolName: c.ToolName, Side: c.Side, Kind: c.Kind, Tool: c.Tool, Status: c.Status,
		PairID: c.PairID, CallKey: c.CallKey, Remote: c.Remote, StartedAt: c.StartedAt, EndedAt: c.EndedAt, ContextItems: contextItemBodies(c.ContextItems),
		ContextItemsTruncated: c.ContextItemsTruncated, ServerName: c.ServerName, Access: c.Access,
		DeclaredOperation: c.DeclaredOperation, DeclaredMismatch: c.DeclaredMismatch, Activity: activityBodyOf(c.Activity),
	}
}

func omissionBodyOf(o Omission) OmissionBody {
	return OmissionBody{
		TurnRef: o.TurnRef, ConversationRef: o.ConversationRef, AgentID: o.AgentID, OccurredAt: o.OccurredAt, Kind: o.Kind,
		Subject: o.Subject, ReasonCode: o.ReasonCode, Reason: o.Reason, Confidence: o.Confidence,
		Evidence: EvidenceBody{ToolCallIDs: slicesx.NonNil(o.Evidence.ToolCallIDs), ContextItemRefs: slicesx.NonNil(o.Evidence.ContextItemRefs), EvidenceIDs: slicesx.NonNil(o.Evidence.EvidenceIDs)},
	}
}

func turnDetailBody(d TurnDetail) TurnDetailBody {
	out := TurnDetailBody{
		TurnFields: d.TurnFields, Cost: costDetailBody(d.Cost), Span: d.Span, ConversationKey: d.ConversationKey, Agent: nullableOf(d.Agent), PrincipalRef: d.PrincipalRef,
		Closed: d.Closed, ToolCalls: make([]ToolCallBody, len(d.ToolCalls)), OutsideTool: activityBodyOf(d.OutsideTool),
		ProtocolCalls:  ProtocolCallsBody{Count: d.ProtocolCalls.Count, Methods: d.ProtocolCalls.Methods, Operations: d.ProtocolCalls.Operations},
		ModelTransport: d.ModelTransport, Prompts: d.Prompts, Omissions: make([]OmissionBody, len(d.Omissions)), UnavailableOmission: d.Unavailable,
		Selections: make([]SelectionBody, len(d.Selections)), RetrievedItems: d.RetrievedItems, DeliveredItems: d.DeliveredItems,
		Delivered: contextItemBodies(d.Delivered.Shown), DeliveredTruncated: d.Delivered.Truncated, RetrievedComplete: d.RetrievedComplete,
		Scores: d.Scores.Items, ScoresTruncated: d.Scores.Truncated,
	}
	for i, s := range d.Selections {
		out.Selections[i] = SelectionBody{
			ID: s.ID, Span: s.Span, Name: s.Name, Kind: s.Kind, Reason: s.Reason, Status: s.Status, Basis: s.Basis, Received: s.Received,
			Kept: s.Kept, Discarded: contextItemBodies(s.Discarded.Shown), DiscardedTruncated: s.Discarded.Truncated,
			UnsureOrigins: s.UnsureOrigins.Shown, UnsureOriginsTruncated: s.UnsureOrigins.Truncated,
		}
	}
	for i, c := range d.ToolCalls {
		out.ToolCalls[i] = toolCallBodyOf(c)
	}
	for i, o := range d.Omissions {
		out.Omissions[i] = omissionBodyOf(o)
	}
	if s := d.Step; s != nil {
		out.Step = api.Some(StepContextBody{RunRef: s.RunRef, RunName: s.RunName, StepName: s.StepName, StepStatus: s.StepStatus, Attempt: s.Attempt})
	}
	if c := d.Conversation; c != nil {
		out.Conversation = api.Some(ConversationContextBody{
			TurnCount: c.TurnCount, Position: c.Position, PrevTurnRef: c.PrevTurnRef, NextTurnRef: c.NextTurnRef, StartedAt: c.StartedAt,
			EndedAt: c.EndedAt, FirstSeen: c.FirstSeen, Topics: c.Topics, Title: c.Title, OmissionsByKind: c.OmissionsByKind,
			Cost: costBody(c.Cost),
		})
	}
	return out
}

func latestBodyOf(l *LatestSource) api.Nullable[LatestSourceBody] {
	if l == nil {
		return api.Nullable[LatestSourceBody]{}
	}
	return api.Some(LatestSourceBody{Version: l.Version, VersionFacts: nullableOf(l.VersionFacts), Hash: l.Hash, ObservedAt: l.ObservedAt, Deleted: l.Deleted, Level: l.Level})
}
