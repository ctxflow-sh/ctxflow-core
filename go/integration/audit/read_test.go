//go:build integration

package audit

import (
	"encoding/csv"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The read API of the trail: listAuditEvents and exportAuditEvents.
const (
	eventsPath = orgAPI + "/audit-events"
	csvPath    = orgAPI + "/audit-events.csv"
)

type apiActor struct {
	Kind  string  `json:"kind"`
	ID    *string `json:"id"`
	Label *string `json:"label"`
}

// apiEvent is an AuditEvent of the contract.
type apiEvent struct {
	ID              string         `json:"id"`
	OccurredAt      time.Time      `json:"occurredAt"`
	Actor           apiActor       `json:"actor"`
	Action          string         `json:"action"`
	TargetType      string         `json:"targetType"`
	TargetID        string         `json:"targetId"`
	TargetLabel     *string        `json:"targetLabel"`
	ProjectID       *string        `json:"projectId"`
	ProjectName     *string        `json:"projectName"`
	EnvironmentID   *string        `json:"environmentId"`
	EnvironmentName *string        `json:"environmentName"`
	Changes         map[string]any `json:"changes"`
}

// query is path with q.
func query(path string, q url.Values) string { return path + "?" + q.Encode() }

// page reads one page of the list as cred.
func page(t *testing.T, c call, cred harness.Credential, q url.Values) harness.Page[apiEvent] {
	t.Helper()
	return harness.OK[harness.Page[apiEvent]](t, harness.Get(t, c.s, cred, query(eventsPath, q)))
}

func idsOf(items []apiEvent) []string {
	return harness.Pluck(items, func(e apiEvent) string { return e.ID })
}

// stamp is an instant to the millisecond, the precision the comparisons ask of the API.
func stamp(at time.Time) time.Time { return at.UTC().Truncate(time.Millisecond) }

// expected is the AuditEvent of a row; names are the current names of projects and environments by id, and an id with
// no name reads null.
func expected(t *testing.T, e event, names map[string]string) apiEvent {
	t.Helper()
	changes := map[string]any{}
	harness.DecodeJSON(t, e.Changes, &changes)
	name := func(id *string) *string {
		if n, ok := names[str(id)]; ok {
			return &n
		}
		return nil
	}
	return apiEvent{
		ID: e.ID, OccurredAt: stamp(e.OccurredAt), Actor: apiActor{e.ActorKind, e.ActorID, e.ActorLabel},
		Action: e.Action, TargetType: e.TargetType, TargetID: e.TargetID, TargetLabel: e.TargetLabel,
		ProjectID: e.ProjectID, ProjectName: name(e.ProjectID),
		EnvironmentID: e.EnvironmentID, EnvironmentName: name(e.EnvironmentID), Changes: changes,
	}
}

// readBack checks that the reader of c finds the row a mutation just recorded.
func (c call) readBack(t *testing.T, e event) {
	t.Helper()
	q := url.Values{"target": {e.TargetID}, "action": {e.Action}, "limit": {"100"}}
	r := harness.Get(t, c.s, c.reader, query(eventsPath, q))
	if r.Status != http.StatusOK {
		t.Errorf("AC-1: read back of %s -> %d: %s", e.Action, r.Status, r.Body)
		return
	}
	items := harness.OK[harness.Page[apiEvent]](t, r).Items
	i := slices.IndexFunc(items, func(got apiEvent) bool { return got.ID == e.ID })
	if i < 0 {
		t.Errorf("AC-1: %s: row %s is not in the list %v", e.Action, e.ID, idsOf(items))
		return
	}
	got, want := items[i], expected(t, e, nil)
	// the names are the current ones and have their own case
	got.OccurredAt, got.ProjectName, got.EnvironmentName = stamp(got.OccurredAt), nil, nil
	harness.Equal(t, "AC-1: "+e.Action+" read back", got, want)
}

// trail is organization A of a world with rows of both kinds of actor, of several targets and of several ages.
type trail struct {
	*projectSuite
	keySecret string
	keyLabel  string
	otherID   string // a project a service key created
}

// newTrail records the rows with no read back, then dates three of them 2, 10 and 20 days ago.
func newTrail(t *testing.T) *trail {
	t.Helper()
	f := &trail{projectSuite: newProjectSuite(t), keyLabel: "Audit-Ingest-Key"}
	f.reader = harness.Credential{}
	a := f.w.A.Tenant
	env := f.projectPath() + "/environments/" + a.EnvironmentID
	_, old := f.record(t, http.MethodPatch, f.projectPath(), map[string]any{"name": "first name"})
	_, older := f.record(t, http.MethodPatch, f.projectPath(), map[string]any{"name": "second name"})
	_, recent := f.record(t, http.MethodPost, f.projectPath()+"/score-configs",
		map[string]any{"name": "audited", "valueType": "like"})
	r, _ := f.record(t, http.MethodPost, env+"/api-keys", map[string]any{"name": f.keyLabel})
	f.keySecret = harness.Decode[secretAnswer](t, r).Secret
	machine := f.call
	machine.cred = harness.Bearer(f.w.A.ServiceKeys[harness.RoleAdmin].Secret)
	r, _ = machine.record(t, http.MethodPost, harness.ProjectsPath, map[string]any{"name": "by machine"})
	f.otherID = harness.IDOf(t, r)
	f.record(t, http.MethodPatch, f.projectPath(), map[string]any{"name": "current name"})
	// the API cannot date a row and the table is append only
	for id, days := range map[string]int{recent.ID: 2, old.ID: 10, older.ID: 20} {
		harness.ExecWithoutTriggers(t, `update audit_event set occurred_at = now() - make_interval(days => $2) where id = $1`,
			id, days)
	}
	return f
}

// newestFirst are the rows of the trail in the order of the list.
func (f *trail) newestFirst(t *testing.T) []event {
	t.Helper()
	ids := harness.Rows[string](t, `select id from audit_event where tenant_id = $1 order by occurred_at desc, id desc`,
		f.tenant)
	rows := events(t, f.tenant)
	return harness.Pluck(ids, func(id string) event {
		return harness.Find(t, rows, id, func(e event) bool { return e.ID == id })
	})
}

func TestReadEvents(t *testing.T) {
	f := newTrail(t)
	t.Run("AC-1: owner and admin list every field, newest first, with the current names", f.fields)
	t.Run("AC-1: a deleted project keeps its name until it is purged", f.deletedNames)
	t.Run("AC-2: each filter narrows and combined filters are ANDed", f.filters)
	t.Run("AC-2: invalid filters answer 400", f.invalid)
}

func (f *trail) names() map[string]string {
	a := f.w.A.Tenant
	return map[string]string{a.ProjectID: "current name", a.EnvironmentID: "prod", f.otherID: "by machine"}
}

func (f *trail) fields(t *testing.T) {
	from := url.Values{"from": {time.Now().Add(-30 * day).Format(time.RFC3339)}, "limit": {"100"}}
	rows := f.newestFirst(t)
	want := harness.Pluck(rows, func(e event) apiEvent { return expected(t, e, f.names()) })
	for _, role := range []harness.Role{harness.RoleOwner, harness.RoleAdmin} {
		got := page(t, f.call, f.w.A.As(role), from)
		for i := range got.Items {
			got.Items[i].OccurredAt = stamp(got.Items[i].OccurredAt)
		}
		harness.Equal(t, string(role)+": events", got.Items, want)
		harness.Equal(t, string(role)+": next cursor", got.NextCursor, (*string)(nil))
	}
	kinds := harness.Pluck(want, func(e apiEvent) string { return e.Actor.Kind })
	harness.AssertHas(t, "actor kinds of the fixture", kinds, "user", "service_key")
	body := string(harness.Get(t, f.s, f.cred, query(eventsPath, from)).Body)
	if strings.Contains(body, f.keySecret) {
		t.Error("the list carries the secret of the api key")
	}
}

// deletedNames: a soft-deleted project can be restored, so its rows read the current names; a purged one reads null.
func (f *trail) deletedNames(t *testing.T) {
	r, _ := f.record(t, http.MethodPost, harness.ProjectsPath, map[string]any{"name": "short lived"})
	id := harness.IDOf(t, r)
	path := harness.ProjectsPath + "/" + id
	r, _ = f.record(t, http.MethodPost, path+"/environments", map[string]any{"name": "gone"})
	env := harness.IDOf(t, r)
	f.record(t, http.MethodDelete, path, nil)
	f.assertNames(t, id, env, 3, "short lived", "gone")

	f.record(t, http.MethodPost, path+"/purge", nil)
	harness.RunTaskUntil(t, f.s, harness.TaskPurgeSweep, func() bool {
		_, ok := harness.FindProjectRow(t, id)
		return !ok
	}, 0)
	f.assertNames(t, id, env, 4, "", "")
}

// assertNames checks the names on the rows of a project; only the rows of its environment env have an environment name.
func (f *trail) assertNames(t *testing.T, id, env string, rows int, project, environment string) {
	t.Helper()
	items := page(t, f.call, f.cred, url.Values{"projectId": {id}, "limit": {"100"}}).Items
	harness.Equal(t, "rows of the project", len(items), rows)
	harness.AssertHas(t, "environments of the rows", harness.Pluck(items, func(e apiEvent) string { return str(e.EnvironmentID) }), env)
	for _, e := range items {
		want := [3]string{id, project, ""}
		if str(e.EnvironmentID) == env {
			want[2] = environment
		}
		harness.Equal(t, e.Action+": project id and names", [3]string{str(e.ProjectID), str(e.ProjectName), str(e.EnvironmentName)}, want)
	}
}

// filterCase is a query and the rows, by hand from the specification, that it keeps.
type filterCase struct {
	name string
	q    url.Values
	keep func(event) bool
}

func (f *trail) filterCases() []filterCase {
	a := f.w.A.Tenant
	service := f.w.A.ServiceKeys[harness.RoleAdmin].ID
	ago := func(days int) []string {
		return []string{time.Now().Add(-time.Duration(days) * day).Format(time.RFC3339)}
	}
	age := func(e event) time.Duration { return time.Since(e.OccurredAt) }
	week := func(e event) bool { return age(e) < 7*day }
	both := func(keep func(event) bool) func(event) bool {
		return func(e event) bool { return week(e) && keep(e) }
	}
	return []filterCase{
		{"the default window is the last 7 days", url.Values{}, week},
		{"from", url.Values{"from": ago(15)}, func(e event) bool { return age(e) < 15*day }},
		{
			"from and to",
			url.Values{"from": ago(15), "to": ago(5)},
			func(e event) bool { return age(e) > 5*day && age(e) < 15*day },
		},
		{"actorId of a user", url.Values{"actorId": {f.owner.id}}, both(func(e event) bool { return str(e.ActorID) == f.owner.id })},
		{"actorId of a service key", url.Values{"actorId": {service}}, both(func(e event) bool { return str(e.ActorID) == service })},
		{"one targetType", url.Values{"targetType": {"api_key"}}, both(func(e event) bool { return e.TargetType == "api_key" })},
		{
			"several targetType",
			url.Values{"targetType": {"api_key", "score_field"}},
			both(func(e event) bool { return e.TargetType == "api_key" || e.TargetType == "score_field" }),
		},
		{"action", url.Values{"action": {"project.renamed"}}, both(func(e event) bool { return e.Action == "project.renamed" })},
		{"projectId", url.Values{"projectId": {a.ProjectID}}, both(func(e event) bool { return str(e.ProjectID) == a.ProjectID })},
		{"target by id", url.Values{"target": {f.otherID}}, both(func(e event) bool { return e.TargetID == f.otherID })},
		{
			"target by a part of the label, any case",
			url.Values{"target": {"ingest-KEY"}},
			both(func(e event) bool { return str(e.TargetLabel) == f.keyLabel }),
		},
		{
			"combined",
			url.Values{"actorId": {f.owner.id}, "targetType": {"project"}, "projectId": {a.ProjectID}, "from": ago(30)},
			func(e event) bool {
				return str(e.ActorID) == f.owner.id && e.TargetType == "project" && str(e.ProjectID) == a.ProjectID
			},
		},
		{
			"combined with no match",
			url.Values{"actorId": {service}, "targetType": {"api_key"}},
			func(event) bool { return false },
		},
	}
}

func (f *trail) filters(t *testing.T) {
	rows := f.newestFirst(t)
	for _, c := range f.filterCases() {
		t.Run(c.name, func(t *testing.T) {
			want := harness.Pluck(harness.Select(rows, c.keep), func(e event) string { return e.ID })
			if len(want) == len(rows) || (len(want) == 0 && c.name != "combined with no match") {
				t.Fatalf("the fixture does not tell this filter: %d of %d rows", len(want), len(rows))
			}
			c.q.Set("limit", "100")
			harness.Equal(t, "ids", idsOf(page(t, f.call, f.cred, c.q).Items), want)
		})
	}
}

func (f *trail) invalid(t *testing.T) {
	now := time.Now()
	for name, q := range map[string]url.Values{
		"from after to":       {"from": {now.Format(time.RFC3339)}, "to": {now.Add(-day).Format(time.RFC3339)}},
		"from is no instant":  {"from": {"yesterday"}},
		"unknown targetType":  {"targetType": {"span"}},
		"limit over 100":      {"limit": {"101"}},
		"cursor over 512":     {"cursor": {strings.Repeat("a", 513)}},
		"not a cursor":        {"cursor": {"not-a-cursor"}},
		"cursor with garbage": {"cursor": {"!!!"}},
	} {
		t.Run(name, func(t *testing.T) {
			harness.AssertEnvelope(t, harness.Get(t, f.s, f.cred, query(eventsPath, q)), http.StatusBadRequest)
		})
	}
}

// renamed records n renames of the project of o.
func renamed(t *testing.T, o licensedOrg, n int) {
	t.Helper()
	for i := range n {
		o.record(t, http.MethodPatch, harness.ProjectsPath+"/"+o.org.ProjectID, map[string]any{"name": "name " + strconv.Itoa(i)})
	}
}

// AC-3: every row exactly once across the pages.
func TestEventPages(t *testing.T) {
	l := newLicensing(t)
	l.instanceCert(t, featureLog)
	o := newLicensedOrg(t, l.s, "audit-pages")
	renamed(t, o, 53)
	// rows of the same instant must not be lost or repeated at a page boundary; the API cannot make them
	harness.ExecWithoutTriggers(t, `update audit_event set occurred_at = date_trunc('second', now() - interval '1 hour')
		where id in (select id from audit_event where tenant_id = $1 order by occurred_at limit 6)`, o.tenant)
	all := harness.Rows[string](t, `select id from audit_event where tenant_id = $1 order by occurred_at desc, id desc`, o.tenant)
	sizes := func(t *testing.T, q string) ([]int, []string) {
		pages := harness.Pages[apiEvent](t, o.s, o.cred, eventsPath+"?"+q)
		n := harness.Pluck(pages, func(p harness.Page[apiEvent]) int { return len(p.Items) })
		var ids []string
		for _, p := range pages {
			ids = append(ids, idsOf(p.Items)...)
		}
		return n, ids
	}
	for _, c := range []struct {
		name, q string
		sizes   []int
	}{
		{"the default limit is 50", "", []int{50, 3}},
		{"limit 4 cuts inside rows of one instant", "limit=4", append(slices.Repeat([]int{4}, 13), 1)},
	} {
		t.Run("AC-3: "+c.name, func(t *testing.T) {
			n, ids := sizes(t, c.q)
			harness.Equal(t, "page sizes", n, c.sizes)
			harness.Equal(t, "ids", ids, all)
		})
	}
	t.Run("AC-3: a tampered cursor answers 400", func(t *testing.T) {
		cursor := harness.Deref(t, page(t, o.call, o.cred, url.Values{"limit": {"4"}}).NextCursor, "nextCursor")
		for _, tampered := range []string{"!" + cursor, cursor + "!"} {
			r := harness.Get(t, o.s, o.cred, query(eventsPath, url.Values{"cursor": {tampered}}))
			harness.AssertEnvelope(t, r, http.StatusBadRequest)
		}
	})
}

var readRoutes = []string{eventsPath, csvPath}

// AC-4: only owners and admins of the organization read its trail, and only with a session.
func TestReadAccess(t *testing.T) {
	f := newProjectSuite(t)
	f.record(t, http.MethodPatch, f.projectPath(), map[string]any{"name": "of organization A"})
	t.Run("AC-4: member and viewer are forbidden; keys are not accepted; anonymous is unauthorized", f.refused)
	t.Run("AC-4: organization B sees no row of A, whatever it filters by", f.isolated)
}

func (f *projectSuite) refused(t *testing.T) {
	a := f.w.A
	before := harness.SnapshotWorld(t, f.w)
	for _, path := range readRoutes {
		for _, role := range []harness.Role{harness.RoleMember, harness.RoleViewer} {
			harness.AssertCode(t, harness.Get(t, f.s, a.As(role), path), http.StatusForbidden, "FORBIDDEN")
		}
		f.assertKeysRefused(t, path)
		harness.AssertCode(t, harness.Get(t, f.s, harness.Anonymous, path), http.StatusUnauthorized, "UNAUTHORIZED")
	}
	before.AssertUnchanged(t, f.w)
}

func (f *projectSuite) assertKeysRefused(t *testing.T, path string) {
	t.Helper()
	for _, c := range harness.APICredentials(f.w.A) {
		if c.Credential.Cookie == "" {
			harness.AssertKeyNotAccepted(t, harness.Get(t, f.s, c.Credential, path))
		}
	}
	ingest := harness.Get(t, f.s, harness.Bearer(f.w.A.IngestKey), path)
	if ingest.Status != http.StatusUnauthorized && ingest.Status != http.StatusForbidden {
		t.Errorf("ingest key on %s -> %d", path, ingest.Status)
	}
}

func (f *projectSuite) isolated(t *testing.T) {
	a, b := f.w.A.Tenant, f.w.B.As(harness.RoleOwner)
	ofA := harness.Pluck(events(t, a.TenantID), func(e event) string { return e.ID })
	ofB := harness.Pluck(events(t, f.w.B.Tenant.TenantID), func(e event) string { return e.ID })
	mine := idsOf(page(t, f.call, b, url.Values{"limit": {"100"}}).Items)
	slices.Sort(mine)
	slices.Sort(ofB)
	harness.Equal(t, "rows of B", mine, ofB)
	for name, q := range map[string]url.Values{
		"actorId":   {"actorId": {f.owner.id}},
		"projectId": {"projectId": {a.ProjectID}},
		"target":    {"target": {a.ProjectID}},
	} {
		harness.Equal(t, name+" of A", idsOf(page(t, f.call, b, q).Items), []string{})
	}
	text := string(harness.Get(t, f.s, b, csvPath).RequireStatus(t, http.StatusOK).Body)
	for _, ofTheOther := range append(ofA, a.ProjectID, "of organization A") {
		if strings.Contains(text, ofTheOther) {
			t.Errorf("the CSV of B carries %q of A", ofTheOther)
		}
	}
}

// AC-5: the read needs audit_log; audit_record only records.
func TestReadLicense(t *testing.T) {
	l := newLicensing(t)
	none := newLicensedOrg(t, l.s, "audit-read-none")
	record := newLicensedOrg(t, l.s, "audit-read-record")
	licensed := newLicensedOrg(t, l.s, "audit-read-log")
	l.orgCert(t, record.tenant, map[string]any{}, featureRecord)
	l.orgCert(t, licensed.tenant, map[string]any{}, featureLog)
	renamed(t, record, 1)
	notLicensed := map[string]any{"code": "feature_not_licensed", "feature": featureLog}
	for name, o := range map[string]licensedOrg{"no feature": none, "only audit_record": record} {
		t.Run("AC-5: "+name+" answers 403 for the list and the CSV", func(t *testing.T) {
			for _, path := range readRoutes {
				e := harness.AssertCode(t, harness.Get(t, o.s, o.cred, path), http.StatusForbidden, "LICENSE_REQUIRED")
				harness.Equal(t, path+": data", e.Data, notLicensed)
			}
		})
	}
	t.Run("AC-5: audit_log reads", func(t *testing.T) {
		harness.Equal(t, "events", len(page(t, licensed.call, licensed.cred, url.Values{}).Items), 0)
		harness.Get(t, licensed.s, licensed.cred, csvPath).RequireStatus(t, http.StatusOK)
	})
}

var csvHeader = []string{
	"occurred_at", "actor_kind", "actor_id", "actor_label", "action", "target_type", "target_id", "target_label",
	"project_id", "project_name", "environment_id", "environment_name", "changes",
}

// guarded is a cell as the CSV injection guard writes it.
func guarded(cell string) string {
	if cell != "" && strings.ContainsRune("=+-@\t\r", rune(cell[0])) {
		return "'" + cell
	}
	return cell
}

// csvRow is the CSV row of an event, with the instant and the changes in a canonical form.
func csvRow(t *testing.T, e apiEvent) []string {
	t.Helper()
	cells := []string{
		e.Actor.Kind, str(e.Actor.ID), str(e.Actor.Label), e.Action, e.TargetType, e.TargetID, str(e.TargetLabel),
		str(e.ProjectID), str(e.ProjectName), str(e.EnvironmentID), str(e.EnvironmentName),
	}
	row := []string{stamp(e.OccurredAt).Format(time.RFC3339Nano)}
	for _, c := range cells {
		row = append(row, guarded(c))
	}
	return append(row, harness.JSON(t, e.Changes))
}

// export downloads the CSV of q, checks its headers and returns its rows in the form of csvRow, and its text.
func export(t *testing.T, c call, q url.Values) ([][]string, string) {
	t.Helper()
	r := harness.Get(t, c.s, c.cred, query(csvPath, q)).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "content type", r.Header.Get("Content-Type"), "text/csv; charset=utf-8")
	disposition, params, err := mime.ParseMediaType(r.Header.Get("Content-Disposition"))
	if err != nil || disposition != "attachment" || !regexp.MustCompile(`^audit-log-.+-.+\.csv$`).MatchString(params["filename"]) {
		t.Errorf("content disposition %q", r.Header.Get("Content-Disposition"))
	}
	records, err := csv.NewReader(strings.NewReader(string(r.Body))).ReadAll()
	if err != nil || len(records) == 0 {
		t.Fatalf("not a CSV: %v\n%s", err, r.Body)
	}
	harness.Equal(t, "header", records[0], csvHeader)
	rows := records[1:]
	for _, row := range rows {
		at, err := time.Parse(time.RFC3339Nano, row[0])
		if err != nil {
			t.Fatalf("occurred_at %q: %v", row[0], err)
		}
		row[0] = stamp(at).Format(time.RFC3339Nano)
		changes := map[string]any{}
		harness.DecodeJSON(t, row[len(row)-1], &changes)
		row[len(row)-1] = harness.JSON(t, changes)
	}
	return rows, string(r.Body)
}

// listRows are the CSV rows that the list of the same filters says.
func listRows(t *testing.T, c call, q url.Values) [][]string {
	t.Helper()
	q = maps.Clone(q)
	q.Set("limit", "100")
	items := harness.Paged[apiEvent](t, c.s, c.cred, query(eventsPath, q))
	return harness.Pluck(items, func(e apiEvent) []string { return csvRow(t, e) })
}

// AC-6: the CSV holds the rows of the list, guarded against injection, with no secret.
func TestExportEvents(t *testing.T) {
	f := newTrail(t)
	secrets := []string{f.keySecret, f.keySecret[len(f.keySecret)-20:]}
	t.Run("AC-6: the rows of the list, for the same filters", func(t *testing.T) {
		for name, q := range map[string]url.Values{
			"default window":  {},
			"30 days":         {"from": {time.Now().Add(-30 * day).Format(time.RFC3339)}},
			"actor and types": {"actorId": {f.owner.id}, "targetType": {"api_key", "score_field"}},
			"target":          {"target": {"ingest-key"}},
			"project":         {"projectId": {f.w.A.Tenant.ProjectID}, "action": {"project.renamed"}},
		} {
			t.Run(name, func(t *testing.T) {
				rows, text := export(t, f.call, q)
				want := listRows(t, f.call, q)
				if len(want) == 0 {
					t.Fatal("the fixture has no row for these filters")
				}
				harness.Equal(t, "rows", rows, want)
				for _, secret := range secrets {
					if strings.Contains(text, secret) {
						t.Errorf("the CSV carries a secret: %q", secret)
					}
				}
			})
		}
	})
	t.Run("AC-6: a cell that a spreadsheet would run starts with a quote", f.injection)
}

func (f *trail) injection(t *testing.T) {
	keys := f.projectPath() + "/environments/" + f.w.A.Tenant.EnvironmentID + "/api-keys"
	for _, name := range []string{"=1+1", "+2", "-3", "@cmd"} {
		f.record(t, http.MethodPost, keys, map[string]any{"name": name})
	}
	// the API may trim a leading tab or CR, so SQL makes these labels
	for _, label := range []string{"\tafter a tab", "\rafter a CR"} {
		_, e := f.record(t, http.MethodPost, keys, map[string]any{"name": "to relabel"})
		harness.ExecWithoutTriggers(t, `update audit_event set target_label = $2, actor_label = $2 where id = $1`, e.ID, label)
	}
	rows, _ := export(t, f.call, url.Values{})
	labels := harness.Pluck(rows, func(row []string) string { return row[slices.Index(csvHeader, "target_label")] })
	harness.AssertHas(t, "guarded labels", labels, "'=1+1", "'+2", "'-3", "'@cmd", "'\tafter a tab", "'\rafter a CR")
	harness.Equal(t, "rows", rows, listRows(t, f.call, url.Values{}))
}

// AC-6: every row of the window, past the largest page of the list.
func TestExportEveryRow(t *testing.T) {
	l := newLicensing(t)
	l.instanceCert(t, featureLog)
	o := newLicensedOrg(t, l.s, "audit-export-all")
	renamed(t, o, 120)
	rows, _ := export(t, o.call, url.Values{})
	harness.Equal(t, "number of rows", len(rows), 120)
	harness.Equal(t, "rows", rows, listRows(t, o.call, url.Values{}))
}
