package analytics

import (
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// CatalogCounts are the counters shared by the documents and the chunks of the catalog. A chunk counts once per turn,
// however many tool calls returned it in that turn.
type CatalogCounts struct {
	// Retrieved is the distinct (turn, item) pairs: how many times the agent retrieved the item.
	Retrieved int `json:"retrieved"`
	// Turns is the distinct turns that retrieved it.
	Turns int `json:"turns"`
	// LastRetrievedAt is the time of the latest retrieval.
	LastRetrievedAt string `json:"lastRetrievedAt" format:"date-time"`
	// Versions is at most the 20 latest declared source_version values seen, newest first.
	Versions []string `json:"versions"`
	// VersionsCount is how many distinct versions were seen in all.
	VersionsCount int `json:"versionsCount"`
}

// CatalogDocument is a document as identified by the declared source_id; SourceID is nil for the unknown source.
type CatalogDocument struct {
	CatalogCounts
	SourceID    *string
	SourceTitle *string
	// VersionFacts are the facts of each entry of Versions, same order; nil where not computable.
	VersionFacts []*VersionFacts
	// VersionsLookedUp is whether the series of the source was looked up (the request named an environment).
	VersionsLookedUp bool
	Chunks           int
}

// CatalogChunk is a chunk as identified by its item_ref.
type CatalogChunk struct {
	CatalogCounts
	ItemRef string `json:"itemRef"`
	Kind    string `json:"kind"`
	// FilteredOut is, of the turns Retrieved counts, those in which a selection step declared that it received the chunk
	// and did not pass it on; only steps that report what they received are covered.
	FilteredOut int `json:"filteredOut" doc:"Of the turns that retrieved counts, those in which a reranker, filter or decision step received the chunk and did not pass it on. Retrieved counts the turns in which a search or a step gave the chunk, and a discard counts only in those turns, so this is never more than retrieved. Steps that do not report what they received do not count."`
	// FilteredMostlyBy is the name of the step that did it in most turns, ties by name; nil when none did.
	FilteredMostlyBy *string `json:"filteredMostlyBy" nullable:"true" doc:"The step that filtered the chunk out in most turns, ties by name; null when it was never filtered out. A step with no selection name takes the name the turn view shows: its tool name, else its span name."`
}

// CatalogCoverage is how many retrievals declared no source, over all of them.
type CatalogCoverage struct {
	Retrieved     int `json:"retrieved"`
	WithoutSource int `json:"withoutSource"`
}

// CatalogDocumentsPage is a page of the documents with the coverage of the whole consulted set.
type CatalogDocumentsPage struct {
	Items      []CatalogDocument
	NextCursor *string
	Coverage   CatalogCoverage
}

// CatalogChunksPage is a page of the chunks of one document.
type CatalogChunksPage struct {
	Items      []CatalogChunk
	NextCursor *string
}

// addFiltered sets on each chunk of a page in how many turns a selection step left it out.
func addFiltered(items []CatalogChunk, filtered map[string]filteredChunk) {
	for i := range items {
		if f, ok := filtered[items[i].ItemRef]; ok {
			items[i].FilteredOut, items[i].FilteredMostlyBy = f.Turns, &f.MostlyBy
		}
	}
}

// filteredChunk is in how many turns selection steps left one chunk out and the step that did it in most of them.
type filteredChunk struct {
	Turns    int
	MostlyBy string
}

// countCursor is the position of a count-sorted page: the count and the hash key of the last row, and the highest
// item id the first page saw (a best-effort bound, not a snapshot).
type countCursor struct {
	Count int64
	Key   string
	AsOf  int64
}

// parseCountCursor decodes `[count, key, asOf]`; ok is false on anything else.
func parseCountCursor(cursor string) (countCursor, bool) {
	parts := decodeCursor(cursor)
	if len(parts) < 3 {
		return countCursor{}, false
	}
	count, ok := safeInt(parts[0])
	key, keyOK := parts[1].(string)
	asOf, asOfOK := safeInt(parts[2])
	if !ok || !keyOK || !asOfOK {
		return countCursor{}, false
	}
	return countCursor{Count: count, Key: key, AsOf: asOf}, true
}

// catalogCounts is the counters of a catalog row as the wire carries them.
func catalogCounts(retrieved, turns int32, last time.Time, versions []string, versionsCount int32) CatalogCounts {
	if versions == nil {
		versions = []string{}
	}
	return CatalogCounts{
		Retrieved: int(retrieved), Turns: int(turns), LastRetrievedAt: wire.ISO(last), Versions: versions,
		VersionsCount: int(versionsCount),
	}
}

// catalogNextCursor is the cursor of the page cut at `limit` rows (nil on the last page): the count and key of its
// last row and the bound of the first page.
func catalogNextCursor(fetched, limit int, retrieved int32, key string, rowAsOf int64, after *countCursor) *string {
	if fetched <= limit {
		return nil
	}
	asOf := rowAsOf
	if after != nil {
		asOf = after.AsOf
	}
	return new(encodeCursor(int64(retrieved), key, asOf))
}
