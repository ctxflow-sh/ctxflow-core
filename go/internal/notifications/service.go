package notifications

import (
	"context"
	"maps"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/instance"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/pagecursor"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/versioncheck"
)

const (
	boxArchived     = "archived"
	notFoundMessage = "Notification not found"
	blockingMessage = "A blocking notification cannot be archived or deleted"
)

// UsageReader gives the month usage of an organization; the instance module implements it.
type UsageReader interface {
	Usage(ctx context.Context, tenantID string) (instance.Usage, error)
}

// LicenseReader gives the license status of the instance; the license module implements it.
type LicenseReader interface {
	LicenseStatus(ctx context.Context) (license.Status, error)
}

// VersionReader gives what is known about the running version; the versioncheck module implements it.
type VersionReader interface {
	Status(ctx context.Context) (versioncheck.Status, error)
}

// RebuildReader counts the chains that wait to be rebuilt; the instance module implements it.
type RebuildReader interface {
	PendingRebuild(ctx context.Context) (pending int, capped bool, err error)
}

// Sources are what the conditions are computed from. A process that only records events needs none.
type Sources struct {
	Usage   UsageReader
	License LicenseReader
	Rebuild RebuildReader
	Version VersionReader
	// ManualRebuild is true when the upgrade mode leaves the rebuild to the operator.
	ManualRebuild bool
	// IsAdmin says who is an instance administrator.
	IsAdmin func(email string, verified bool) bool
}

// Service holds the use cases of the notification centre.
type Service struct {
	pool    *db.Pool
	sources Sources
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool, sources Sources) *Service {
	return &Service{pool: pool, sources: sources}
}

// Viewer is who reads and marks notifications.
type Viewer struct {
	UserID        string
	Email         string
	EmailVerified bool
	// TenantID is the active organization; empty when the session has none.
	TenantID      string
	InstanceAdmin bool
}

// Viewer is the Viewer of a signed-in user.
func (s *Service) Viewer(userID, email string, emailVerified bool, tenantID string) Viewer {
	return Viewer{
		UserID: userID, Email: email, EmailVerified: emailVerified, TenantID: tenantID,
		InstanceAdmin: s.sources.IsAdmin(email, emailVerified),
	}
}

// scopes are the tenants of the transactions that reach what v sees; "" is what no organization owns.
func (v Viewer) scopes() []string {
	if v.TenantID == "" {
		return []string{""}
	}
	return []string{v.TenantID, ""}
}

// within runs fn in a transaction of the organization tenantID, or in one with no tenant when it is empty.
func (s *Service) within(ctx context.Context, tenantID string, mode txmode.Mode, fn func(context.Context, db.Handle) error) error {
	if tenantID == "" {
		return db.WithoutTenant(ctx, s.pool, mode, func(ctx context.Context, tx db.Unscoped) error { return fn(ctx, tx) })
	}
	return db.WithTenant(ctx, s.pool, tenantID, db.Options{Snapshot: mode == txmode.Snapshot},
		func(ctx context.Context, tx db.TenantTx) error { return fn(ctx, tx) })
}

// Query is what a list asks for.
type Query struct {
	// Box is "archived" for what is archived; anything else is the inbox.
	Box string
	// Severity filters by exact severity; empty is every one.
	Severity string
	// Unread keeps only the unread ones (true) or the read ones (false); nil keeps both.
	Unread *bool
	Cursor string
	Limit  int
}

func (q Query) matches(n Notification) bool {
	return n.Archived == (q.Box == boxArchived) && (q.Severity == "" || string(n.Severity) == q.Severity) &&
		(q.Unread == nil || n.Read != *q.Unread)
}

// params are the events the query asks for, one more than a page.
func (q Query) params(after position) ListEventsParams {
	archived := q.Box == boxArchived
	p := ListEventsParams{
		IsArchived: &archived, Severity: ptrx.NilIfZero(q.Severity), AfterAt: ptrx.NilIfZero(after.At), AfterID: after.ID,
		RowLimit: wire.Int32(q.Limit + 1),
	}
	if q.Unread != nil {
		read := !*q.Unread
		p.IsRead = &read
	}
	return p
}

// Page is one page of the list.
type Page struct {
	Items []Notification
	// NextCursor is nil on the last page.
	NextCursor *string
}

// List returns the conditions, on the first page, and then the events, newest first.
func (s *Service) List(ctx context.Context, v Viewer, q Query) (Page, error) {
	after, err := decodeCursor(q.Cursor)
	if err != nil {
		return Page{}, err
	}
	items := []Notification{}
	if q.Cursor == "" {
		conditions, err := s.conditions(ctx, v)
		if err != nil {
			return Page{}, err
		}
		items = slicesx.Filter(conditions, q.matches)
	}
	events, err := s.events(ctx, v, q.params(after))
	if err != nil {
		return Page{}, err
	}
	page := pagecursor.Cut(events, q.Limit, encodeCursor)
	return Page{Items: append(items, page.Items...), NextCursor: page.Next}, nil
}

// eventScope is what one query of events reaches: an organization, or with no tenant the personal events of the viewer
// and those of the instance.
type eventScope struct {
	tenantID        *string
	includeInstance bool
}

// eachScope runs fn in a transaction of each scope of v.
func (s *Service) eachScope(ctx context.Context, v Viewer, mode txmode.Mode, fn func(context.Context, db.Handle, eventScope) error) error {
	for _, tenantID := range v.scopes() {
		scope := eventScope{tenantID: ptrx.NilIfZero(tenantID), includeInstance: tenantID == "" && v.InstanceAdmin}
		err := s.within(ctx, tenantID, mode, func(ctx context.Context, tx db.Handle) error { return fn(ctx, tx, scope) })
		if err != nil {
			return err
		}
	}
	return nil
}

// events returns the events of every scope of v that params asks for, newest first, at most params.RowLimit.
func (s *Service) events(ctx context.Context, v Viewer, params ListEventsParams) ([]Notification, error) {
	out := []Notification{}
	err := s.eachScope(ctx, v, txmode.Snapshot, func(ctx context.Context, tx db.Handle, scope eventScope) error {
		p := params
		p.ViewerID, p.TenantID, p.IncludeInstance = v.UserID, scope.tenantID, scope.includeInstance
		found, err := readEvents(ctx, tx, p)
		out = append(out, found...)
		return err
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, compareEvents)
	return out[:min(len(out), int(params.RowLimit))], nil
}

// conditions returns the conditions that are true for v and not deleted, in their order, with what v did with them.
func (s *Service) conditions(ctx context.Context, v Viewer) ([]Notification, error) {
	found, err := s.trueConditions(ctx, v)
	if err != nil || len(found) == 0 {
		return found, err
	}
	receipts, err := s.receipts(ctx, v, found)
	if err != nil {
		return nil, err
	}
	out := []Notification{}
	for _, n := range found {
		r := receipts[n.ID]
		// A blocking condition stays in the inbox whatever its receipt says.
		if r.DeletedAt != nil && !n.Blocking {
			continue
		}
		n.Read, n.Archived = r.ReadAt != nil, r.ArchivedAt != nil && !n.Blocking
		out = append(out, n)
	}
	slices.SortFunc(out, compareConditions)
	return out, nil
}

// receipts returns what v did with the conditions of found, by key.
func (s *Service) receipts(ctx context.Context, v Viewer, found []Notification) (map[string]ReadConditionReceiptsRow, error) {
	out := map[string]ReadConditionReceiptsRow{}
	for _, tenantID := range v.scopes() {
		keys := []string{}
		for _, n := range found {
			if n.Scope.TenantID == tenantID {
				keys = append(keys, n.ID)
			}
		}
		if len(keys) == 0 {
			continue
		}
		err := s.within(ctx, tenantID, txmode.Snapshot, func(ctx context.Context, tx db.Handle) error {
			rows, err := conditionReceipts(ctx, tx, v.UserID, keys)
			maps.Copy(out, rows)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Summary is what the bell and the banner slot show.
type Summary struct {
	// Unread counts the unread notifications of the inbox, Critical those of them that are critical.
	Unread   int
	Critical int
	// Banner is the blocking notification with the highest priority, read or not; nil when none. More counts the others.
	Banner *Notification
	More   int
}

// unreadConditions are the conditions of found that are unread and in the inbox.
func unreadConditions(found []Notification) []Notification {
	only := true
	return slicesx.Filter(found, Query{Unread: &only}.matches)
}

// Summary counts the unread notifications and picks the banner.
func (s *Service) Summary(ctx context.Context, v Viewer) (Summary, error) {
	conditions, err := s.conditions(ctx, v)
	if err != nil {
		return Summary{}, err
	}
	out := Summary{}
	for _, n := range unreadConditions(conditions) {
		out.Unread++
		if n.Severity == SeverityCritical {
			out.Critical++
		}
	}
	err = s.eachScope(ctx, v, txmode.Snapshot, func(ctx context.Context, tx db.Handle, scope eventScope) error {
		unread, critical, err := countUnread(ctx, tx, CountUnreadEventsParams{
			ViewerID: v.UserID, TenantID: scope.tenantID, IncludeInstance: scope.includeInstance,
		})
		out.Unread += unread
		out.Critical += critical
		return err
	})
	if err != nil {
		return Summary{}, err
	}
	out.Banner, out.More = banner(conditions)
	return out, nil
}

// find returns the notification of ref that v sees now, or NOT_FOUND.
func (s *Service) find(ctx context.Context, v Viewer, ref string) (Notification, error) {
	id, kind, ok := parseRef(ref)
	if !ok {
		return Notification{}, apierr.NewNotFound(notFoundMessage)
	}
	var found []Notification
	var err error
	if kind == TypeCondition {
		found, err = s.conditions(ctx, v)
	} else {
		found, err = s.events(ctx, v, ListEventsParams{ID: &id, RowLimit: 1})
	}
	if err != nil {
		return Notification{}, err
	}
	i := slices.IndexFunc(found, func(n Notification) bool { return n.ID == id })
	if i < 0 {
		return Notification{}, apierr.NewNotFound(notFoundMessage)
	}
	return found[i], nil
}
