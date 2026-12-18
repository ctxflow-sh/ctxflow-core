package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jsonx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// queried runs one generated query and says which one failed.
func queried[P, R any](ctx context.Context, what string, query func(context.Context, P) (R, error), arg P) (R, error) {
	r, err := query(ctx, arg)
	if err != nil {
		var zero R
		return zero, fmt.Errorf("%s: %w", what, err)
	}
	return r, nil
}

// loadSignalArms is the ways each signal holds in the environment (any time, any agent): each is a
// narrowed existence probe, never an aggregate over a window.
func loadSignalArms(ctx context.Context, tx db.TenantTx, env db.Environment) (signalArms, error) {
	r, err := New(db.Q(tx)).ProbeSignals(ctx, ProbeSignalsParams{ReceivedFloor: env.ReceivedFrom(),
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
	})
	if err != nil {
		return signalArms{}, fmt.Errorf("probe signals: %w", err)
	}
	return signalArms(r), nil
}

// signalArms is which probe of each signal holds.
type signalArms ProbeSignalsRow

// present is the signals with at least one probe that holds.
func (a signalArms) present() map[Signal]bool {
	return map[Signal]bool{
		SignalAgentTurns: a.AgentTurns, SignalIdentity: a.IdentityConversation || a.IdentityUser,
		SignalTools: a.ToolsTool || a.ToolsRetrieval, SignalRetrievalIDs: a.RetrievalIds, SignalItemMetadata: a.ItemMetadata,
		SignalItemHash: a.ItemHash, SignalIndexWrites: a.IndexWritesUpsert || a.IndexWritesDelete,
		SignalSourceReads: a.SourceReadsParse || a.SourceReadsDelete || a.SourceReadsWrite,
	}
}

// loadSignals is the signals that hold in the environment.
func loadSignals(ctx context.Context, tx db.TenantTx, env db.Environment) (map[Signal]bool, error) {
	arms, err := loadSignalArms(ctx, tx, env)
	if err != nil {
		return nil, err
	}
	return arms.present(), nil
}

// seenAt is the first and last time a present signal was seen (nil when its rows carry no time).
type seenAt struct{ First, Last *time.Time }

// loadSignalTimes is the first and last time of each signal that holds, by signal; an absent arm is not read.
func loadSignalTimes(ctx context.Context, tx db.TenantTx, env db.Environment, arms signalArms) (map[Signal]seenAt, error) {
	raw, err := New(db.Q(tx)).SignalTimes(ctx, SignalTimesParams{ReceivedFloor: env.ReceivedFrom(),
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		AgentTurns: arms.AgentTurns, IdentityConversation: arms.IdentityConversation, IdentityUser: arms.IdentityUser,
		ToolsTool: arms.ToolsTool, ToolsRetrieval: arms.ToolsRetrieval, RetrievalIds: arms.RetrievalIds,
		ItemMetadata: arms.ItemMetadata, ItemHash: arms.ItemHash, IndexWritesUpsert: arms.IndexWritesUpsert,
		IndexWritesDelete: arms.IndexWritesDelete, SourceReadsParse: arms.SourceReadsParse,
		SourceReadsDelete: arms.SourceReadsDelete, SourceReadsWrite: arms.SourceReadsWrite,
	})
	if err != nil {
		return nil, fmt.Errorf("signal times: %w", err)
	}
	var body map[string]*time.Time
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("signal times: %w", err)
	}
	all := map[Signal]seenAt{}
	for _, sig := range computedSignals {
		key := strings.ReplaceAll(string(sig), "-", "_")
		all[sig] = seenAt{body[key+"_first"], body[key+"_last"]}
	}
	out := map[Signal]seenAt{}
	for s, present := range arms.present() {
		if present {
			out[s] = all[s]
		}
	}
	return out, nil
}

// derivedSeen is whether a derived capability was seen among the newest spans, and the time of the latest row.
type derivedSeen struct {
	Present bool
	Last    *time.Time
}

func derivedOf(rows []time.Time, err error) (derivedSeen, error) {
	if err != nil {
		return derivedSeen{}, fmt.Errorf("derived capability: %w", err)
	}
	if len(rows) == 0 {
		return derivedSeen{}, nil
	}
	return derivedSeen{Present: true, Last: &rows[0]}, nil
}

// loadDerived is calls, record reads and record writes: each one bounded read under the caller's transaction.
func loadDerived(ctx context.Context, tx db.TenantTx, env db.Environment) (calls, reads, writes derivedSeen, err error) {
	q := New(db.Q(tx))
	calls, err = derivedOf(q.DerivedCalls(ctx, DerivedCallsParams{ReceivedFloor: env.ReceivedFrom(), TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID}))
	if err != nil {
		return
	}
	reads, err = derivedOf(q.DerivedRecordReads(ctx, DerivedRecordReadsParams{ReceivedFloor: env.ReceivedFrom(), TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID}))
	if err != nil {
		return
	}
	writes, err = derivedOf(q.DerivedRecordWrites(ctx, DerivedRecordWritesParams{ReceivedFloor: env.ReceivedFrom(), TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID}))
	return
}

// loadIgnored is `environment.ignored_attributes` as the ingest stores it.
func loadIgnored(ctx context.Context, tx db.TenantTx, env db.Environment) ([]byte, error) {
	return queried(ctx, "ignored attributes", New(db.Q(tx)).IgnoredAttributes, IgnoredAttributesParams{TenantID: env.TenantID, EnvironmentID: env.EnvironmentID})
}

// loadPipelineWins is true when the environment has events of the pipeline: they win over the observer's.
func loadPipelineWins(ctx context.Context, tx db.TenantTx, env db.Environment) (bool, error) {
	return queried(ctx, "pipeline wins", New(db.Q(tx)).PipelineWins, PipelineWinsParams{ReceivedFloor: env.ReceivedFrom(),
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
	})
}

// eventKinds tells whether the environment has document events and record events.
func loadEventKinds(ctx context.Context, tx db.TenantTx, env db.Environment) (hasDocument, hasRecord bool, err error) {
	r, err := New(db.Q(tx)).DocumentEventKinds(ctx, DocumentEventKindsParams{ReceivedFloor: env.ReceivedFrom(),
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
	})
	if err != nil {
		return false, false, fmt.Errorf("document event kinds: %w", err)
	}
	return r.HasDocument, r.HasRecord, nil
}

// coverageRow is one index with its live chunks at an instant and those that declare their source and version.
type coverageRow struct {
	IndexName string
	Level     string
	Live      int
	Covered   int
}

func loadCoverage(ctx context.Context, tx db.TenantTx, env db.Environment, at time.Time) ([]coverageRow, error) {
	rows, err := New(db.Q(tx)).ChunkCoverage(ctx, ChunkCoverageParams{ReceivedFloor: env.ReceivedFrom(),
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, At: at,
	})
	if err != nil {
		return nil, fmt.Errorf("chunk coverage: %w", err)
	}
	out := make([]coverageRow, len(rows))
	for i, r := range rows {
		out[i] = coverageRow{r.IndexName, r.Level, int(r.Live), int(r.Covered)}
	}
	return out, nil
}

// dailyRow is the changes of one UTC day.
type dailyRow struct {
	Day                                 string
	Inserts, Updates, Deletes, Baseline int
}

func loadDaily(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) ([]dailyRow, error) {
	rows, err := New(db.Q(tx)).ChunkDaily(ctx, ChunkDailyParams{ReceivedFloor: env.ReceivedFrom(),
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		RangeFrom: env.RaiseToFloor(from), RangeTo: to,
	})
	if err != nil {
		return nil, fmt.Errorf("chunk daily: %w", err)
	}
	out := make([]dailyRow, len(rows))
	for i, r := range rows {
		out[i] = dailyRow{r.Day, int(r.Inserts), int(r.Updates), int(r.Deletes), int(r.Baselines)}
	}
	return out, nil
}

// sourcesTotals are the totals over every source of the list.
type sourcesTotals struct {
	Observed       int `json:"observed"`
	Changed        int `json:"changed"`
	DeletedIndexed int `json:"deleted_indexed"`
	Behind         int `json:"behind"`
}

// sourceRow is one source of the sorted list, as the query reads it.
type sourceRow struct {
	RN             int     `json:"rn"`
	SourceName     string  `json:"source_name"`
	SourceID       string  `json:"source_id"`
	Version        *string `json:"version"`
	Hash           *string `json:"hash"`
	Level          string  `json:"level"`
	Op             string  `json:"op"`
	LastChangedAt  *string `json:"last_changed_at"`
	FirstObserved  string  `json:"first_observed_at"`
	Chunks         int     `json:"chunks"`
	UpToDate       *bool   `json:"up_to_date"`
	UnknownWhy     *string `json:"unknown_why"`
	DeletedIndexed bool    `json:"deleted_indexed"`
}

// loadSources reads the totals and one page (up to limit rows after offset) of the sources as of at.
func loadSources(ctx context.Context, tx db.TenantTx, env db.Environment, from, at time.Time, hasIndex bool, offset, limit int) (sourcesTotals, []sourceRow, error) {
	rows, err := New(db.Q(tx)).SourcesPage(ctx, SourcesPageParams{ReceivedFloor: env.ReceivedFrom(),
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		RangeFrom: from, At: at, HasIndex: hasIndex, RowOffset: int64(offset), RowLimit: int64(limit),
	})
	if err != nil {
		return sourcesTotals{}, nil, fmt.Errorf("sources page: %w", err)
	}
	totals, page, err := splitParts[sourcesTotals, sourceRow]("sources", "row", slicesx.Map(rows, func(r SourcesPageRow) partRow { return partRow(r) }))
	if err != nil {
		return sourcesTotals{}, nil, err
	}
	return totals, page, nil
}

// partRow is a row of a query that answers with one totals row and the rows of a page, told apart by part.
type partRow struct {
	Part string
	Body []byte
}

// splitParts decodes the totals row and the rows named rowPart of a query that answers in parts. what names them in the error.
func splitParts[Totals, Row any](what, rowPart string, rows []partRow) (Totals, []Row, error) {
	var totals Totals
	var page []Row
	for _, r := range rows {
		switch r.Part {
		case "totals":
			if err := json.Unmarshal(r.Body, &totals); err != nil {
				return totals, nil, fmt.Errorf("%s totals: %w", what, err)
			}
		case rowPart:
			var row Row
			if err := json.Unmarshal(r.Body, &row); err != nil {
				return totals, nil, fmt.Errorf("%s %s: %w", what, rowPart, err)
			}
			page = append(page, row)
		}
	}
	return totals, page, nil
}

// recordSourceRow is a data source with the distinct records read from it and written to it.
type recordSourceRow struct {
	DataSource string
	Records    int
	Written    int
}

// loadRecords reads up to limit rows of the records of [from, to) by data source after offset, as of asOf.
func loadRecords(ctx context.Context, tx db.TenantTx, env db.Environment, from, to, asOf time.Time, offset, limit int) ([]recordSourceRow, error) {
	rows, err := New(db.Q(tx)).RecordsRead(ctx, RecordsReadParams{ReceivedFloor: env.ReceivedFrom(),
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		RangeFrom: env.RaiseToFloor(from), RangeTo: to, AsOf: asOf, RowOffset: int64(offset), RowLimit: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("records read: %w", err)
	}
	out := make([]recordSourceRow, len(rows))
	for i, r := range rows {
		out[i] = recordSourceRow{r.DataSource, int(r.Records), int(r.Written)}
	}
	return out, nil
}

// recordVersionRow is one record of a window: its latest read and its latest written version.
type recordVersionRow struct {
	SourceID      string     `json:"source_id"`
	DataSource    *string    `json:"data_source"`
	RecordID      *string    `json:"record_id"`
	LastReadAt    *time.Time `json:"last_read_at"`
	Reads         int        `json:"reads"`
	LastVersion   *string    `json:"last_version"`
	LastWrittenAt *time.Time `json:"last_written_at"`
	Writer        *string    `json:"writer"`
	Writes        int        `json:"writes"`
}

// loadRecordVersions reads up to limit records of [from, to) after offset, optionally of one data source, as of asOf.
func loadRecordVersions(ctx context.Context, tx db.TenantTx, env db.Environment, from, to, asOf time.Time, source *string, offset, limit int) ([]recordVersionRow, error) {
	bodies, err := New(db.Q(tx)).RecordVersions(ctx, RecordVersionsParams{ReceivedFloor: env.ReceivedFrom(),
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		RangeFrom: env.RaiseToFloor(from), RangeTo: to, AsOf: asOf, Source: source, RowOffset: int64(offset), RowLimit: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("record versions: %w", err)
	}
	return jsonx.DecodeAll[recordVersionRow](bodies, "record versions")
}

// deliveredTotals are the totals of the items delivered in a window.
type deliveredTotals struct {
	Turns   int   `json:"turns"`
	Chunks  int   `json:"chunks"`
	Buckets []int `json:"buckets"`
}

// deliveredDoc is a document with the chunks delivered from it.
type deliveredDoc struct {
	SourceID  string  `json:"source_id"`
	Title     *string `json:"title"`
	Delivered int     `json:"delivered"`
	Turns     int     `json:"turns"`
}

// loadDelivered reads the items delivered in [from, to): the totals and the documents delivered most.
func loadDelivered(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) (deliveredTotals, []deliveredDoc, error) {
	rows, err := New(db.Q(tx)).Delivered(ctx, DeliveredParams{ReceivedFloor: env.ReceivedFrom(),
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		RangeFrom: env.RaiseToFloor(from), RangeTo: to,
	})
	if err != nil {
		return deliveredTotals{}, nil, fmt.Errorf("delivered: %w", err)
	}
	totals, docs, err := splitParts[deliveredTotals, deliveredDoc]("delivered", "doc", slicesx.Map(rows, func(r DeliveredRow) partRow { return partRow(r) }))
	if err != nil {
		return deliveredTotals{}, nil, err
	}
	return totals, slicesx.NonNil(docs), nil
}

// neverCounts are the totals and the guard counts every row of a never-retrieved page repeats.
type neverCounts struct {
	Total      int `json:"total"`
	NeverTotal int `json:"never_total"`
	Retrieved  int `json:"retrieved"`
	Matched    int `json:"matched"`
}

// neverDocument is a document with live chunks nobody retrieved; a nil Key is the empty page.
type neverDocument struct {
	neverCounts
	SourceID   *string `json:"source_id"`
	IndexCount int     `json:"index_count"`
	LiveChunks int     `json:"live_chunks"`
	Never      int     `json:"never"`
	Since      string  `json:"since"`
	Key        *string `json:"key"`
}

// neverChunk is a live chunk nobody retrieved; a nil Key is the empty page.
type neverChunk struct {
	neverCounts
	IndexName     string  `json:"index_name"`
	ChunkID       string  `json:"chunk_id"`
	SourceID      *string `json:"source_id"`
	SourceVersion *string `json:"source_version"`
	Since         string  `json:"since"`
	SinceText     string  `json:"since_text"`
	Key           *string `json:"key"`
}

// neverCursor is the keyset position after which a never-retrieved page starts.
type neverCursor struct {
	// Never is the never-retrieved chunks of the last document (documents level).
	Never int
	// Since is the in-index time of the last chunk, as Postgres prints it (chunks level).
	Since string
	Key   string
}

func loadNeverDocuments(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time, after *neverCursor, limit int) ([]neverDocument, error) {
	p := NeverRetrievedDocumentsParams{ReceivedFloor: env.ReceivedFrom(),
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		RangeFrom: env.RaiseToFloor(from), RangeTo: to, RowLimit: int64(limit),
	}
	if after != nil {
		p.HasCursor, p.CursorNever, p.CursorKey = true, int64(after.Never), after.Key
	}
	bodies, err := New(db.Q(tx)).NeverRetrievedDocuments(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("never retrieved documents: %w", err)
	}
	return jsonx.DecodeAll[neverDocument](bodies, "never retrieved documents")
}

func loadNeverChunks(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time, after *neverCursor, limit int) ([]neverChunk, error) {
	p := NeverRetrievedChunksParams{ReceivedFloor: env.ReceivedFrom(),
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		RangeFrom: env.RaiseToFloor(from), RangeTo: to, RowLimit: int64(limit),
	}
	if after != nil {
		p.HasCursor, p.CursorSince, p.CursorKey = true, after.Since, after.Key
	}
	bodies, err := New(db.Q(tx)).NeverRetrievedChunks(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("never retrieved chunks: %w", err)
	}
	return jsonx.DecodeAll[neverChunk](bodies, "never retrieved chunks")
}

// loadRetrievalIDCoverage is the retrievals with an identified item over the newest retrieval calls of the environment.
func loadRetrievalIDCoverage(ctx context.Context, tx db.TenantTx, env db.Environment) (num, den int, err error) {
	r, err := New(db.Q(tx)).RetrievalIDCoverage(ctx, RetrievalIDCoverageParams{ReceivedFloor: env.ReceivedFrom(),
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
	})
	if err != nil {
		return 0, 0, fmt.Errorf("s4 coverage: %w", err)
	}
	return int(r.Num), int(r.Den), nil
}

// loadSourceTitles is the declared title of each source of ids, by source id.
func loadSourceTitles(ctx context.Context, tx db.TenantTx, env db.Environment, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := New(db.Q(tx)).SourceTitles(ctx, SourceTitlesParams{ReceivedFloor: env.ReceivedFrom(),
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, SourceIds: ids,
	})
	if err != nil {
		return nil, fmt.Errorf("source titles: %w", err)
	}
	for _, r := range rows {
		out[r.SourceKey] = r.Title
	}
	return out, nil
}

// loadSourceVersions is the version series of the sources of ids of one artifact kind, by source id and then by
// version key (a declared version or a hash).
func loadSourceVersions(ctx context.Context, tx db.TenantTx, env db.Environment, ids []string, kind string) (map[string]map[string]VersionFacts, error) {
	result := map[string]map[string]VersionFacts{}
	if len(ids) == 0 {
		return result, nil
	}
	rows, err := New(db.Q(tx)).SourceVersions(ctx, SourceVersionsParams{ReceivedFloor: env.ReceivedFrom(),
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Kind: kind, SourceIds: ids,
	})
	if err != nil {
		return nil, fmt.Errorf("source versions: %w", err)
	}
	aliases := map[string][]hashAlias{}
	for _, r := range rows {
		fact := versionFactOf(r)
		forSource := result[r.SourceKey]
		if forSource == nil {
			forSource = map[string]VersionFacts{}
			result[r.SourceKey] = forSource
		}
		forSource[r.Val] = fact
		for _, h := range r.Hashes {
			aliases[r.SourceKey] = append(aliases[r.SourceKey], hashAlias{h, fact})
		}
	}
	// A hash of a version points at that version (the earliest one when it is under two), unless it is itself the
	// key of another one.
	for id, forSource := range result {
		for _, a := range aliases[id] {
			if _, ok := forSource[a.hash]; !ok {
				forSource[a.hash] = a.fact
			}
		}
	}
	return result, nil
}

func versionFactOf(r SourceVersionsRow) VersionFacts {
	fact := VersionFacts{VersionOrdinal: int(r.Ordinal)}
	if r.ByVersion {
		fact.Value = strp(r.Val)
	}
	if r.HasFirstAt {
		fact.FirstSeenAt = strp(wire.ISO(r.FirstAt))
	}
	return fact
}

type hashAlias struct {
	hash string
	fact VersionFacts
}
