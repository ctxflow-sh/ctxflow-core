package analytics

import "github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"

// CatalogDocumentBody is a document of the catalog on the wire.
type CatalogDocumentBody struct {
	CatalogCounts
	SourceID         *string                      `json:"sourceId" nullable:"true"`
	SourceTitle      *string                      `json:"sourceTitle" nullable:"true"`
	VersionFacts     []api.Nullable[VersionFacts] `json:"versionFacts"`
	VersionsLookedUp bool                         `json:"versionsLookedUp"`
	Chunks           int                          `json:"chunks"`
}

// CatalogDocumentsBody is the documents page on the wire.
type CatalogDocumentsBody struct {
	Items      []CatalogDocumentBody `json:"items"`
	NextCursor *string               `json:"nextCursor" nullable:"true" minLength:"1"`
	Coverage   CatalogCoverage       `json:"coverage"`
}

// CatalogChunksBody is the chunks page on the wire.
type CatalogChunksBody struct {
	Items      []CatalogChunk `json:"items"`
	NextCursor *string        `json:"nextCursor" nullable:"true" minLength:"1"`
}

func catalogDocumentsBody(p CatalogDocumentsPage) CatalogDocumentsBody {
	items := make([]CatalogDocumentBody, len(p.Items))
	for i, d := range p.Items {
		facts := make([]api.Nullable[VersionFacts], len(d.VersionFacts))
		for j, f := range d.VersionFacts {
			facts[j] = nullableOf(f)
		}
		items[i] = CatalogDocumentBody{
			CatalogCounts: d.CatalogCounts, SourceID: d.SourceID, SourceTitle: d.SourceTitle, VersionFacts: facts,
			VersionsLookedUp: d.VersionsLookedUp, Chunks: d.Chunks,
		}
	}
	return CatalogDocumentsBody{Items: items, NextCursor: p.NextCursor, Coverage: p.Coverage}
}

func catalogChunksBody(p CatalogChunksPage) CatalogChunksBody {
	return CatalogChunksBody(p)
}
