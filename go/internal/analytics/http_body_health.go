package analytics

import "github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"

// The wire body of the health read. The domain type holds Figure values; the body wraps each one as a FigureBody.

// HealthTilesBody is the four primary tiles.
type HealthTilesBody struct {
	Stale            FigureBody[Ratio] `json:"stale"`
	MissingRetrieval FigureBody[Ratio] `json:"missing-retrieval"`
	NeverRetrieved   FigureBody[Ratio] `json:"never-retrieved"`
	FailedTools      FigureBody[Ratio] `json:"failed-tools"`
}

// HealthRangeBody is the range applied.
type HealthRangeBody struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// LastReceivedBody is the newest event per side.
type LastReceivedBody struct {
	Agent     *string `json:"agent" nullable:"true"`
	Ingestion *string `json:"ingestion" nullable:"true"`
}

// HealthIngestBody is the ingestion figures.
type HealthIngestBody struct {
	Received     FigureBody[IngestReceived]     `json:"received"`
	LastReceived LastReceivedBody               `json:"lastReceived"`
	Rejections   FigureBody[[]KeyLastRejection] `json:"rejections"`
}

// HealthPipelinesBody is the pipeline figures.
type HealthPipelinesBody struct {
	Runs       FigureBody[PipelineRunCounts] `json:"runs"`
	FailedRuns FigureBody[Ratio]             `json:"failedRuns"`
	NotThrough FigureBody[int]               `json:"notThrough"`
	Duration   FigureBody[RunDuration]       `json:"duration"`
	LastRuns   FigureBody[LastRuns]          `json:"lastRuns"`
}

// HealthArtifactsBody is the artifact figures.
type HealthArtifactsBody struct {
	Created          FigureBody[ArtifactsCreated] `json:"created"`
	DocumentsUpdated FigureBody[int]              `json:"documentsUpdated"`
	Chunks           FigureBody[ChunkWrites]      `json:"chunks"`
}

// HealthDataBody is the data side.
type HealthDataBody struct {
	Ingest    HealthIngestBody           `json:"ingest"`
	Pipelines HealthPipelinesBody        `json:"pipelines"`
	Artifacts HealthArtifactsBody        `json:"artifacts"`
	Freshness FigureBody[FreshnessTrend] `json:"freshness"`
}

// The rows of "Needs attention", one type per kind.
type (
	// FailedToolItem is a tool with failed calls.
	FailedToolItem struct {
		Kind    string `json:"kind" enum:"failed_tool"`
		Tool    string `json:"tool"`
		Calls   int    `json:"calls"`
		TurnRef string `json:"turnRef"`
	}
	// StaleDocumentItem is a document served stale.
	StaleDocumentItem struct {
		Kind        string  `json:"kind" enum:"stale_document"`
		DocumentRef string  `json:"documentRef"`
		SourceTitle *string `json:"sourceTitle" nullable:"true"`
		Deleted     bool    `json:"deleted"`
		Turns       int     `json:"turns"`
	}
	// NoRetrievalItem is an agent with turns that made no retrieval.
	NoRetrievalItem struct {
		Kind  string   `json:"kind" enum:"no_retrieval"`
		Agent AgentRef `json:"agent"`
		Turns int      `json:"turns"`
	}
	// DeletedStillIndexedItem is a deleted source that the index still holds.
	DeletedStillIndexedItem struct {
		Kind        string  `json:"kind" enum:"deleted_still_indexed"`
		DocumentRef string  `json:"documentRef"`
		SourceTitle *string `json:"sourceTitle" nullable:"true"`
		Chunks      int     `json:"chunks"`
	}
	// StoppedSignalItem is a signal that stopped while turns keep arriving.
	StoppedSignalItem struct {
		Kind    string `json:"kind" enum:"stopped_signal"`
		Signal  string `json:"signal" enum:"agent-turns,identity,tools,retrieval-ids,item-metadata,item-hash,usage,ingestion,index-writes,source-reads,target-system"`
		Name    string `json:"name"`
		DaysAgo int    `json:"daysAgo"`
	}
)

// AttentionItemBody is one row of "Needs attention": one of the five kinds, told apart by `kind`.
type AttentionItemBody = api.Either[FailedToolItem, api.Either[StaleDocumentItem, api.Either[NoRetrievalItem, api.Either[DeletedStillIndexedItem, StoppedSignalItem]]]]

func attentionItemBody(a AttentionItem) AttentionItemBody {
	type itemsFromStale = api.Either[StaleDocumentItem, api.Either[NoRetrievalItem, api.Either[DeletedStillIndexedItem, StoppedSignalItem]]]
	type itemsFromNoRetrieval = api.Either[NoRetrievalItem, api.Either[DeletedStillIndexedItem, StoppedSignalItem]]
	type itemsFromDeleted = api.Either[DeletedStillIndexedItem, StoppedSignalItem]
	switch a.Kind {
	case "failed_tool":
		return AttentionItemBody{A: &FailedToolItem{Kind: a.Kind, Tool: a.Tool, Calls: a.Calls, TurnRef: a.TurnRef}}
	case "stale_document":
		return AttentionItemBody{B: &itemsFromStale{A: &StaleDocumentItem{Kind: a.Kind, DocumentRef: a.DocumentRef, SourceTitle: a.SourceTitle, Deleted: a.Deleted, Turns: a.Turns}}}
	case "no_retrieval":
		return AttentionItemBody{B: &itemsFromStale{B: &itemsFromNoRetrieval{A: &NoRetrievalItem{Kind: a.Kind, Agent: a.Agent, Turns: a.Turns}}}}
	case "deleted_still_indexed":
		return AttentionItemBody{B: &itemsFromStale{B: &itemsFromNoRetrieval{B: &itemsFromDeleted{A: &DeletedStillIndexedItem{Kind: a.Kind, DocumentRef: a.DocumentRef, SourceTitle: a.SourceTitle, Chunks: a.Chunks}}}}}
	}
	return AttentionItemBody{B: &itemsFromStale{B: &itemsFromNoRetrieval{B: &itemsFromDeleted{B: &StoppedSignalItem{Kind: a.Kind, Signal: a.Signal, Name: a.Name, DaysAgo: a.DaysAgo}}}}}
}

// HealthBody is the response of the health read.
type HealthBody struct {
	EnvironmentID    string                       `json:"environmentId"`
	Range            HealthRangeBody              `json:"range"`
	Turns            int                          `json:"turns"`
	LastTurnAt       *string                      `json:"lastTurnAt" nullable:"true"`
	Tiles            HealthTilesBody              `json:"tiles"`
	TurnsByDay       []TurnsDay                   `json:"turnsByDay"`
	FailedRetrievals FigureBody[Ratio]            `json:"failedRetrievals"`
	ContextDelivered FigureBody[DeliveredSummary] `json:"contextDelivered"`
	IndexLag         FigureBody[IndexLagBody]     `json:"indexLag"`
	DataReceived     DataReceived                 `json:"dataReceived"`
	Attention        []AttentionItemBody          `json:"attention"`
	MoreAttention    int                          `json:"moreAttention"`
	NotMeasured      []NotMeasured                `json:"notMeasured"`
	Data             HealthDataBody               `json:"data"`
}

func healthBody(h HealthSummary) HealthBody {
	attention := make([]AttentionItemBody, len(h.Attention))
	for i, a := range h.Attention {
		attention[i] = attentionItemBody(a)
	}
	d := h.Data
	return HealthBody{
		EnvironmentID: h.EnvironmentID, Range: HealthRangeBody{From: h.From, To: h.To}, Turns: h.Turns, LastTurnAt: h.LastTurnAt,
		Tiles: HealthTilesBody{
			Stale: figureBody(h.Tiles.Stale), MissingRetrieval: figureBody(h.Tiles.MissingRetrieval),
			NeverRetrieved: figureBody(h.Tiles.NeverRetrieved), FailedTools: figureBody(h.Tiles.FailedTools),
		},
		TurnsByDay: h.TurnsByDay, FailedRetrievals: figureBody(h.FailedRetrievals), ContextDelivered: figureBody(h.ContextDelivered),
		IndexLag: indexLagBody(h.IndexLag), DataReceived: h.DataReceived, Attention: attention, MoreAttention: h.MoreAttention,
		NotMeasured: h.NotMeasured,
		Data: HealthDataBody{
			Ingest: HealthIngestBody{
				Received: figureBody(d.Ingest.Received), LastReceived: LastReceivedBody(d.Ingest.LastReceived), Rejections: figureBody(d.Ingest.Rejections),
			},
			Pipelines: HealthPipelinesBody{
				Runs: figureBody(d.Pipelines.Runs), FailedRuns: figureBody(d.Pipelines.FailedRuns), NotThrough: figureBody(d.Pipelines.NotThrough),
				Duration: figureBody(d.Pipelines.Duration), LastRuns: figureBody(d.Pipelines.LastRuns),
			},
			Artifacts: HealthArtifactsBody{
				Created: figureBody(d.Artifacts.Created), DocumentsUpdated: figureBody(d.Artifacts.DocumentsUpdated), Chunks: figureBody(d.Artifacts.Chunks),
			},
			Freshness: figureBody(d.Freshness),
		},
	}
}
