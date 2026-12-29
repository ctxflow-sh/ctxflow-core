package analytics

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// CatalogQuery is the filter and the page of a catalog read: an environment of the project and a window of the time
// the retrieving span was received (`From` inclusive, `To` exclusive), all optional.
type CatalogQuery struct {
	Environment *string
	From, To    *time.Time
	// Source keeps the documents read to the one of this source_id; the other reads of the catalog ignore it.
	Source *string
	Page
}

// catalogScopeOf is the scope of a read of the project: the window cut to the millisecond, as the instants the spans keep.
func catalogScopeOf(c tenant.Context, projectID string, q CatalogQuery) catalogScope {
	scope := catalogScope{TenantID: c.TenantID, ProjectID: projectID, Source: q.Source}
	if q.From != nil {
		from := q.From.Truncate(time.Millisecond)
		scope.From = &from
	}
	if q.To != nil {
		to := q.To.Truncate(time.Millisecond)
		scope.To = &to
	}
	return scope
}

// withCursor sets the position of the page of cursor in scope: VALIDATION when it is not one.
func (c *catalogScope) withCursor(cursor string) error {
	if cursor == "" {
		return nil
	}
	after, ok := parseCountCursor(cursor)
	if !ok {
		return invalidCursor()
	}
	c.After, c.AsOf = &after, &after.AsOf
	return nil
}

// catalogRead runs fn over the project of the caller, in one snapshot: NOT_FOUND unless the project (and the
// environment, when given) belongs to its tenant, then the decoded cursor (VALIDATION when it is not one).
func (s *Service) catalogRead(ctx context.Context, c tenant.Context, projectID string, q CatalogQuery, fn func(ctx context.Context, tx db.TenantTx, scope catalogScope) error) error {
	if !c.CanSee(projectID) {
		return apierr.NewNotFound("Project not found")
	}
	scope := catalogScopeOf(c, projectID, q)
	run := func(ctx context.Context, tx db.TenantTx) error {
		// The sort of the whole consulted set stays in memory (transaction-local).
		if err := tx.SetLocal(ctx, db.JIT(false), db.WorkMem(64)); err != nil {
			return err
		}
		if err := scope.withCursor(q.Cursor); err != nil {
			return err
		}
		return fn(ctx, tx, scope)
	}
	if q.Environment != nil {
		// The environment is looked up inside the project: one of another project or tenant is as absent as an unknown one.
		return db.WithEnvironment(ctx, s.pool, c.TenantID, projectID, *q.Environment, db.EnvironmentOptions{Snapshot: true},
			func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
				scope.Environment = &env
				return run(ctx, tx)
			})
	}
	return db.WithTenant(ctx, s.pool, c.TenantID, db.Options{ProjectID: projectID, LimitProjectID: c.ProjectID, Snapshot: true},
		func(ctx context.Context, tx db.TenantTx) error {
			visible, err := loadCatalogProjectVisible(ctx, tx, c.TenantID, projectID)
			if err != nil {
				return err
			}
			if !visible {
				return apierr.NewNotFound("Project not found")
			}
			return run(ctx, tx)
		})
}

// CatalogDocuments is a page of the documents (grouped by declared source_id) the agents retrieved in a project, most
// retrieved first, with the coverage of the whole consulted set. The unknown source is one row, last on the last page.
func (s *Service) CatalogDocuments(ctx context.Context, c tenant.Context, projectID string, q CatalogQuery) (out CatalogDocumentsPage, err error) {
	err = s.catalogRead(ctx, c, projectID, q, func(ctx context.Context, tx db.TenantTx, scope catalogScope) error {
		rows, err := loadCatalogDocuments(ctx, tx, scope, q.Limit+1)
		if err != nil {
			return err
		}
		page := rows[:min(len(rows), q.Limit)]
		series, titles, err := catalogDisplayFacts(ctx, tx, scope, page)
		if err != nil {
			return err
		}
		out.Items = make([]CatalogDocument, len(page))
		for i, r := range page {
			out.Items[i] = catalogDocument(r, scope.Environment != nil, series[r.SourceKey], titles)
		}
		if len(page) > 0 {
			last := page[len(page)-1]
			out.NextCursor = catalogNextCursor(len(rows), q.Limit, last.Retrieved, last.KeyHash, last.AsOf, scope.After)
		}
		// The coverage counts the whole consulted set, the same on every row; an empty page has none.
		if len(rows) > 0 {
			out.Coverage = CatalogCoverage{Retrieved: int(rows[0].CovRetrieved), WithoutSource: int(rows[0].CovWithoutSource)}
		}
		return nil
	})
	return out, err
}

// catalogDisplayFacts is the version series and the titles of the sources of a page: in one environment only, so
// empty project-wide.
func catalogDisplayFacts(ctx context.Context, tx db.TenantTx, scope catalogScope, page []CatalogDocumentsRow) (map[string]map[string]VersionFacts, map[string]string, error) {
	if scope.Environment == nil {
		return nil, nil, nil
	}
	ids := make([]string, 0, len(page))
	for _, r := range page {
		if r.SourceKey != "" {
			ids = append(ids, r.SourceKey)
		}
	}
	series, err := loadSourceVersions(ctx, tx, *scope.Environment, ids, "document")
	if err != nil {
		return nil, nil, err
	}
	titles, err := loadSourceTitles(ctx, tx, *scope.Environment, ids)
	return series, titles, err
}

// catalogDocument is a row of the documents page as the read model.
func catalogDocument(r CatalogDocumentsRow, lookedUp bool, series map[string]VersionFacts, titles map[string]string) CatalogDocument {
	doc := CatalogDocument{
		CatalogCounts:    catalogCounts(r.Retrieved, r.Turns, r.LastRetrievedAt, r.Versions, r.VersionsCount),
		VersionsLookedUp: lookedUp, Chunks: int(r.Chunks), VersionFacts: make([]*VersionFacts, len(r.Versions)),
	}
	if r.SourceKey == "" {
		return doc
	}
	doc.SourceID = new(r.SourceKey)
	if t, ok := titles[r.SourceKey]; ok {
		doc.SourceTitle = new(t)
	}
	for i, v := range r.Versions {
		if key := versionKey(&v, nil); key != nil {
			if f, ok := series[*key]; ok {
				doc.VersionFacts[i] = &f
			}
		}
	}
	return doc
}

// CatalogChunks is a page of the chunks of one document: the declared source_id `source`, or the items that declared none
// when source is nil. Most retrieved first.
func (s *Service) CatalogChunks(ctx context.Context, c tenant.Context, projectID string, q CatalogQuery, source *string) (out CatalogChunksPage, err error) {
	document := ""
	if source != nil {
		document = *source
	}
	err = s.catalogRead(ctx, c, projectID, q, func(ctx context.Context, tx db.TenantTx, scope catalogScope) error {
		rows, err := loadCatalogChunks(ctx, tx, scope, document, q.Limit+1)
		if err != nil {
			return err
		}
		page := rows[:min(len(rows), q.Limit)]
		out.Items = make([]CatalogChunk, len(page))
		refs := make([]string, len(page))
		for i, r := range page {
			refs[i] = r.ItemRef
			out.Items[i] = CatalogChunk{
				CatalogCounts: catalogCounts(r.Retrieved, r.Turns, r.LastRetrievedAt, r.Versions, r.VersionsCount),
				ItemRef:       r.ItemRef, Kind: r.Kind,
			}
		}
		filtered, err := loadCatalogFiltered(ctx, tx, scope, document, refs)
		if err != nil {
			return err
		}
		addFiltered(out.Items, filtered)
		if len(page) > 0 {
			last := page[len(page)-1]
			out.NextCursor = catalogNextCursor(len(rows), q.Limit, last.Retrieved, last.KeyHash, last.AsOf, scope.After)
		}
		return nil
	})
	return out, err
}
