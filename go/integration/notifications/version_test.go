//go:build integration

package notifications

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The kinds of the running version.
const (
	kindSecurity    = "version.security"
	kindAdvisory    = "version.advisory"
	kindUnsupported = "version.unsupported"
	kindOutdated    = "version.outdated"
)

// The version of the server under test and the releases after it.
const (
	runningVersion = "0.8.0"
	nextVersion    = "0.8.1"
	laterVersion   = "0.8.2"
)

// publishedAt is when the release of the stub was published, nine days ago, in seconds since the epoch.
var publishedAt = harness.DateAgo(9).Unix()

const (
	advisories = "https://example.test/advisories/"
	releases   = "https://example.test/releases/"
)

// guide is the action that leads to the upgrade guide of a tag or branch.
func guide(ref string) action {
	return action{Label: "Upgrade guide", Href: "https://github.com/ctxflow-sh/ctxflow-core/blob/" + ref + "/deploy/README.md#upgrade"}
}

func viewAdvisory(id string) action {
	return action{Label: "View advisory", Href: advisories + id}
}

func releaseNotes(version string) action {
	return action{Label: "Release notes", Href: releases + version}
}

// advisory is one advisory of an answer of the hub.
func advisory(severity, fixedIn, id string) map[string]any {
	return map[string]any{"severity": severity, "fixed_in": fixedIn, "advisory_url": advisories + id}
}

// hubAnswer is an answer of the hub. latest "" is a hub that knows no release, which cannot say whether the server is
// outdated; list holds the advisories, the most severe first.
func hubAnswer(latest string, outdated, supported bool, list ...map[string]any) map[string]any {
	found := []any{}
	for _, a := range list {
		found = append(found, a)
	}
	body := map[string]any{
		"latest": nil, "outdated": outdated, "supported": supported, "min_supported": "0.7.0", "advisories": found,
	}
	if latest != "" {
		body["latest"] = map[string]any{"version": latest, "published_at": publishedAt, "notes_url": releases + latest}
	}
	return body
}

// forgetVersionCheck removes the answer of the hub, now and when the test ends: it is one for the whole instance.
func forgetVersionCheck(t *testing.T) {
	t.Helper()
	forget := func() { harness.Exec(t, `delete from version_check`) }
	forget()
	t.Cleanup(forget)
}

// versionSuite is an instance that runs runningVersion, with two instance administrators. The steps share the answer of
// the hub and run in order; each uses releases or advisories of its own, so that no mark carries over.
type versionSuite struct {
	*suite
	hub           *harness.LicenseStub
	admin, second person
}

func TestVersionNotifications(t *testing.T) {
	adminEmail := "admin-" + uuid.NewString() + "@example.test"
	secondEmail := "admin-" + uuid.NewString() + "@example.test"
	hub := harness.StartLicenseStub(t)
	s := harness.StartServer(t, harness.WithEnvMap(map[string]string{
		"CTXFLOW_INSTANCE_ADMINS": adminEmail + "," + secondEmail,
		"CTXFLOW_HUB_URL":         hub.BaseURL,
		"CTXFLOW_TEST_VERSION":    runningVersion,
	}))
	f := &versionSuite{suite: &suite{s: s, w: harness.SeedWorld(t, s)}, hub: hub}
	tenant := harness.SeedTenant(t, "version-notices")
	admin := func(email string) person {
		m := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleViewer, Email: email})
		return person{tenant: tenant, id: m.UserID, cred: harness.Credential{Cookie: m.Cookie}}
	}
	f.admin, f.second = admin(adminEmail), admin(secondEmail)
	forgetVersionCheck(t)
	// The package shares its database: other tests leave instance events, which the administrators would see.
	harness.Exec(t, `delete from notification where tenant_id is null and user_id is null`)

	t.Run("each answer of the hub raises at most one kind, with its severity, texts and actions", f.kinds)
	t.Run("the same release and advisories keep the notification and its marks; another advisory is unread", f.identity)
	t.Run("archived for one administrator only, until the next release", f.archive)
	t.Run("version.security: archive and delete -> 409, it can be marked read", f.blocking)
}

func (f *versionSuite) check(t *testing.T, answer map[string]any) time.Time {
	t.Helper()
	return harness.CheckVersion(t, f.s, f.hub, answer)
}

// versionCase is an answer of the hub and the notification it raises; kind "" raises none.
type versionCase struct {
	name                        string
	answer                      map[string]any
	kind, severity, title, body string
	actions                     []action
}

func versionCases() []versionCase {
	const (
		upgrade     = "Security update: upgrade to " + nextVersion
		oneHigh     = "This server runs 0.8.0, which has a known high severity vulnerability."
		unsupported = "Version 0.8.0 is no longer supported"
	)
	return []versionCase{
		{
			"a high advisory, also unsupported and outdated",
			hubAnswer(nextVersion, true, false, advisory("high", nextVersion, "a")),
			kindSecurity, "critical", upgrade, oneHigh,
			[]action{viewAdvisory("a"), guide("v" + nextVersion)},
		},
		{
			"a critical and a low advisory",
			hubAnswer(nextVersion, true, true, advisory("critical", nextVersion, "b"), advisory("low", nextVersion, "c")),
			kindSecurity, "critical", upgrade, "This server runs 0.8.0, which has 2 known vulnerabilities, the worst of critical severity.",
			[]action{viewAdvisory("b"), guide("v" + nextVersion)},
		},
		{
			"a high advisory and no known release",
			hubAnswer("", false, true, advisory("high", "0.8.3", "d")),
			kindSecurity, "critical", "Security update: upgrade to 0.8.3", oneHigh,
			[]action{viewAdvisory("d"), guide("main")},
		},
		{
			"a medium advisory, also unsupported and outdated",
			hubAnswer(nextVersion, true, false, advisory("medium", nextVersion, "e")),
			kindAdvisory, "warning", upgrade, "This server runs 0.8.0, which has a known medium severity vulnerability.",
			[]action{viewAdvisory("e"), guide("v" + nextVersion)},
		},
		{
			"two low advisories",
			hubAnswer(nextVersion, true, true, advisory("low", nextVersion, "f"), advisory("low", nextVersion, "g")),
			kindAdvisory, "warning", upgrade, "This server runs 0.8.0, which has 2 known vulnerabilities, the worst of low severity.",
			[]action{viewAdvisory("f"), guide("v" + nextVersion)},
		},
		{
			"unsupported, also outdated",
			hubAnswer(nextVersion, true, false),
			kindUnsupported, "warning", unsupported, "Upgrade to 0.8.1 to keep getting fixes.",
			[]action{releaseNotes(nextVersion), guide("v" + nextVersion)},
		},
		{
			"unsupported and no known release",
			hubAnswer("", false, false),
			kindUnsupported, "warning", unsupported, "Upgrade to a newer version to keep getting fixes.",
			[]action{guide("main")},
		},
		{
			"outdated",
			hubAnswer(nextVersion, true, true),
			kindOutdated, "info", "ctxflow 0.8.1 is available", "This server runs 0.8.0.",
			[]action{releaseNotes(nextVersion), guide("v" + nextVersion)},
		},
		{name: "up to date", answer: hubAnswer(runningVersion, false, true)},
		{name: "outdated but no known release", answer: hubAnswer("", true, true)},
	}
}

func (f *versionSuite) kinds(t *testing.T) {
	f.assertEmpty(t, f.admin)
	for _, c := range versionCases() {
		t.Run(c.name, func(t *testing.T) {
			checkedAt := f.check(t, c.answer)
			if c.kind == "" {
				f.assertEmpty(t, f.admin)
				return
			}
			f.assertRaised(t, c, checkedAt)
		})
	}
}

// assertRaised checks that the one notification of the administrator is that of c, in the list and in the summary.
func (f *versionSuite) assertRaised(t *testing.T, c versionCase, checkedAt time.Time) {
	t.Helper()
	page := harness.OKExact[harness.Page[notification]](t, harness.Get(t, f.s, f.admin.cred, route))
	got := harness.Only(t, page.Items, "notifications")
	blocking := c.kind == kindSecurity
	harness.Equal(t, "notification", got, notification{
		Ref: got.Ref, Kind: c.kind, Type: "condition", Severity: c.severity, Blocking: blocking, Scope: "instance",
		Title: c.title, Body: c.body, Actions: c.actions, Occurrences: 1, CreatedAt: got.CreatedAt, LastAt: got.LastAt,
	})
	if got.Ref == "" || len(got.Ref) > 512 {
		t.Errorf("ref %q is not 1 to 512 characters", got.Ref)
	}
	// The publication of the latest release, or the check when the hub knows none.
	at := time.Unix(publishedAt, 0)
	if c.answer["latest"] == nil {
		at = checkedAt
	}
	harness.AssertTimeText(t, "createdAt", got.CreatedAt, at)
	harness.AssertTimeText(t, "lastAt", got.LastAt, at)

	want := summary{Unread: 1}
	if blocking {
		banner := stable(t, got)
		want.Critical, want.Banner = 1, &banner
	}
	harness.Equal(t, "summary", f.summary(t, f.admin), want)
}

func (f *versionSuite) identity(t *testing.T) {
	worst := advisory("critical", nextVersion, "identity-a")
	b, c := advisory("low", nextVersion, "identity-b"), advisory("low", nextVersion, "identity-c")
	f.check(t, hubAnswer(nextVersion, true, true, worst, b, c))
	n := f.only(t, f.admin, "inbox")
	f.changes(t, f.admin, f.second, map[string]any{"read": true}, with(n, true, false))

	for name, list := range map[string][]map[string]any{"checked again": {worst, b, c}, "another order": {worst, c, b}} {
		f.check(t, hubAnswer(nextVersion, true, true, list...))
		harness.Equal(t, name, f.only(t, f.admin, "inbox"), with(n, true, false))
	}

	f.check(t, hubAnswer(nextVersion, true, true, worst, b, c, advisory("low", nextVersion, "identity-d")))
	f.assertNew(t, n, kindSecurity)
}

// assertNew checks that the notification of the administrator is a new one of the kind in place of old: unread, in
// the inbox, and old is out of reach.
func (f *versionSuite) assertNew(t *testing.T, old notification, kind string) {
	t.Helper()
	got := f.only(t, f.admin, "inbox")
	harness.Equal(t, "kind", got.Kind, kind)
	harness.Equal(t, "read, archived", [2]bool{got.Read, got.Archived}, [2]bool{})
	if got.Ref == old.Ref {
		t.Error("the new notification has the ref of the old one")
	}
	harness.Equal(t, "archived box", len(f.list(t, f.admin, "?box=archived")), 0)
	harness.Equal(t, "unread", f.summary(t, f.admin).Unread, 1)
	f.assertUnseen(t, f.admin, old.Ref)
}

func (f *versionSuite) archive(t *testing.T) {
	const release = "0.9.0"
	f.check(t, hubAnswer(release, true, true))
	n := f.only(t, f.admin, "inbox")

	f.changes(t, f.admin, f.second, map[string]any{"archived": true}, with(n, false, true))
	harness.Equal(t, "inbox", len(f.list(t, f.admin, "?box=inbox")), 0)
	harness.Equal(t, "archived box", f.only(t, f.admin, "archived"), with(n, false, true))
	harness.Equal(t, "summary", f.summary(t, f.admin), summary{})
	harness.Equal(t, "the other administrator", f.only(t, f.second, "inbox"), n)
	harness.Equal(t, "summary of the other administrator", f.summary(t, f.second), summary{Unread: 1})

	f.check(t, hubAnswer(release, true, true))
	harness.Equal(t, "checked again, still archived", f.only(t, f.admin, "archived"), with(n, false, true))

	f.check(t, hubAnswer("0.9.1", true, true))
	f.assertNew(t, n, kindOutdated)
}

func (f *versionSuite) blocking(t *testing.T) {
	f.check(t, hubAnswer(laterVersion, true, true, advisory("high", laterVersion, "blocking")))
	n := f.condition(t, f.admin, "inbox")

	f.assertStays(t, f.admin, n)
	f.patchTimeless(t, f.admin, f.second, map[string]any{"read": true}, with(n, true, false))
	harness.Equal(t, "read back", f.condition(t, f.admin, "inbox"), with(n, true, false))
	harness.Equal(t, "still in the banner", harness.Deref(t, f.summary(t, f.admin).Banner, "banner").Ref, n.Ref)
}
