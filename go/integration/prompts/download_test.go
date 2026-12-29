//go:build integration

package prompts

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// downloaded is the body of a download.
type downloaded struct {
	Name     string   `json:"name"`
	Seed     string   `json:"seed"`
	Variants []served `json:"variants"`
}

type served struct {
	Version int    `json:"version"`
	Weight  int    `json:"weight"`
	Text    string `json:"text"`
}

// strongTag is a strong entity tag: quoted, without the weak prefix.
var strongTag = regexp.MustCompile(`^"[^"]+"$`)

// download asks for the prompt of that name with a key (none when empty) and, when not empty, If-None-Match.
func (f *suite) download(t *testing.T, method, key, name, ifNoneMatch string) harness.Resp {
	t.Helper()
	headers := map[string]string{}
	if key != "" {
		headers["Authorization"] = "Bearer " + key
	}
	if ifNoneMatch != "" {
		headers["If-None-Match"] = ifNoneMatch
	}
	return harness.Raw(t, f.s, method, "/v1/prompts/"+name, headers, nil)
}

// assertServed checks that the key gets exactly the prompt want, cacheable by its tag, and returns the tag.
func (f *suite) assertServed(t *testing.T, key string, want downloaded) string {
	t.Helper()
	r := f.download(t, http.MethodGet, key, want.Name, "").RequireStatus(t, http.StatusOK)
	harness.AssertJSONEqual(t, "download of "+want.Name, any(r.Map(t)), harness.JSON(t, want))
	harness.Equal(t, "Cache-Control", r.Header.Get("Cache-Control"), "private, no-cache")
	tag := r.Header.Get("ETag")
	if !strongTag.MatchString(tag) {
		t.Errorf("ETag %q is not a strong tag", tag)
	}
	return tag
}

// liveSeed is the seed of the live publication of the prompt in the environment.
func liveSeed(t *testing.T, promptID string, tn harness.Tenant) string {
	t.Helper()
	rows := rolloutRows(t, promptID, tn.EnvironmentID)
	return harness.First(t, rows[max(len(rows)-1, 0):], "publications").Seed
}

func (f *suite) assertNotModified(t *testing.T, key, ifNoneMatch string) {
	t.Helper()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		r := f.download(t, method, key, nameOfAnswer, ifNoneMatch).RequireStatus(t, http.StatusNotModified)
		harness.Equal(t, method+" 304 body", string(r.Body), "")
	}
}

func TestPromptDownload(t *testing.T) {
	f := newSuite(t)
	t.Run("only what is live is served, by version, with its exact text", f.servesLive)
	t.Run("each environment, project and organization serves its own", f.servesItsOwn)
	t.Run("the entity tag follows the body", f.entityTag)
	t.Run("HEAD answers as GET without a body", f.head)
	t.Run("nothing to serve is one same not found", f.notFound)
	t.Run("a missing, unknown or revoked key is refused", f.refusedKeys)
	t.Run("an archived prompt still serves what is live", f.archivedServes)
	t.Run("a download writes no event and counts no usage", f.writesNothing)
	t.Run("an accepted key is marked as used, a refused one is not", f.marksUse)
}

const (
	quotedText   = "Line one\n\t\"quoted\" <b>&amp;</b> {{ name }} ñ € 漢 \\n  "
	draftText    = "draft that nobody published"
	nameOfAnswer = "answer"
)

func (f *suite) servesLive(t *testing.T) {
	tn := f.newProject(t, "download-live")
	p := f.create(t, tn.ProjectID, nameOfAnswer, quotedText)
	texts := map[int]string{1: quotedText}
	for n := 2; n <= 10; n++ {
		texts[n] = strings.Repeat("v", n)
		f.addVersion(t, tn.ProjectID, p.ID, texts[n])
	}
	f.addVersion(t, tn.ProjectID, p.ID, draftText)
	want := func(variants ...served) downloaded {
		return downloaded{nameOfAnswer, liveSeed(t, p.ID, tn), variants}
	}
	f.publish(t, tn, p.ID, variant{1, 100})
	f.assertServed(t, tn.Secret, want(served{1, 100, texts[1]}))
	// version 10 comes after 2 and 9: the order is that of the numbers
	f.publish(t, tn, p.ID, variant{10, 50}, variant{2, 30}, variant{9, 20})
	f.assertServed(t, tn.Secret, want(served{2, 30, texts[2]}, served{9, 20, texts[9]}, served{10, 50, texts[10]}))
	f.publish(t, tn, p.ID, variant{3, 100})
	f.assertServed(t, tn.Secret, want(served{3, 100, texts[3]}))
}

func (f *suite) servesItsOwn(t *testing.T) {
	first := f.newProject(t, "download-own")
	staging := harness.SeedEnvironment(t, first, "download-own-staging")
	second := f.newProject(t, "download-own-other")
	mine := f.create(t, first.ProjectID, nameOfAnswer, "first project, one")
	f.addVersion(t, first.ProjectID, mine.ID, "first project, two")
	sibling := f.create(t, second.ProjectID, nameOfAnswer, "second project")
	foreign := f.w.B.Tenant
	cred := f.w.B.As(harness.RoleOwner)
	theirs := harness.OK[prompt](t, harness.API(t, f.s, cred, http.MethodPost, promptsPath(foreign.ProjectID),
		map[string]any{"name": nameOfAnswer, "text": "other organization"}))
	f.publish(t, first, mine.ID, variant{1, 100})
	f.publish(t, staging, mine.ID, variant{2, 100})
	f.publish(t, second, sibling.ID, variant{1, 100})
	harness.OK[rollout](t, harness.API(t, f.s, cred, http.MethodPost,
		rolloutsPath(foreign.ProjectID, foreign.EnvironmentID, theirs.ID), map[string]any{"variants": []variant{{1, 100}}}))
	for _, c := range []struct {
		name, id, text string
		env            harness.Tenant
		version        int
	}{
		{"first environment", mine.ID, "first project, one", first, 1},
		{"second environment", mine.ID, "first project, two", staging, 2},
		{"second project", sibling.ID, "second project", second, 1},
		{"other organization", theirs.ID, "other organization", foreign, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.assertServed(t, c.env.Secret,
				downloaded{nameOfAnswer, liveSeed(t, c.id, c.env), []served{{c.version, 100, c.text}}})
		})
	}
}

func (f *suite) entityTag(t *testing.T) {
	tn := f.newProject(t, "download-tag")
	p := f.create(t, tn.ProjectID, nameOfAnswer, "one")
	f.publish(t, tn, p.ID, variant{1, 100})
	body := func(variants ...served) downloaded {
		return downloaded{nameOfAnswer, liveSeed(t, p.ID, tn), variants}
	}
	tag := f.assertServed(t, tn.Secret, body(served{1, 100, "one"}))
	for _, header := range []string{tag, "W/" + tag, `"other", ` + tag, `"other", W/` + tag, "*"} {
		f.assertNotModified(t, tn.Secret, header)
	}
	for _, header := range []string{`"other"`, `"other", "another"`, `W/"other"`} {
		f.download(t, http.MethodGet, tn.Secret, nameOfAnswer, header).RequireStatus(t, http.StatusOK)
	}
	// the body stays: a new unpublished version, a new description and the same publication again
	f.addVersion(t, tn.ProjectID, p.ID, "two")
	f.patch(t, tn.ProjectID, p.ID, map[string]any{"description": "not part of the download"})
	f.publish(t, tn, p.ID, variant{1, 100})
	harness.Equal(t, "tag of the same body", f.assertServed(t, tn.Secret, body(served{1, 100, "one"})), tag)
	f.assertNotModified(t, tn.Secret, tag)
	f.tagChanges(t, tn, p.ID, tag)
}

// tagChanges checks that each change of the body gives a tag not seen before and that the old one no longer matches.
func (f *suite) tagChanges(t *testing.T, tn harness.Tenant, id, tag string) {
	t.Helper()
	seen := map[string]bool{tag: true}
	for _, c := range []struct {
		publication []variant
		want        []served
	}{
		{[]variant{{1, 50}, {2, 50}}, []served{{1, 50, "one"}, {2, 50, "two"}}},
		{[]variant{{1, 90}, {2, 10}}, []served{{1, 90, "one"}, {2, 10, "two"}}},
		{[]variant{{2, 100}}, []served{{2, 100, "two"}}},
	} {
		f.publish(t, tn, id, c.publication...)
		stale := f.download(t, http.MethodGet, tn.Secret, nameOfAnswer, tag).RequireStatus(t, http.StatusOK)
		next := f.assertServed(t, tn.Secret, downloaded{nameOfAnswer, liveSeed(t, id, tn), c.want})
		harness.Equal(t, "tag answered to a stale tag", stale.Header.Get("ETag"), next)
		if seen[next] {
			t.Errorf("tag %s of another body was already used", next)
		}
		seen[next] = true
		tag = next
	}
}

// assertHead checks that HEAD gives the status and the cache headers of GET, without a body.
func (f *suite) assertHead(t *testing.T, key, name string, status int) {
	t.Helper()
	got := f.download(t, http.MethodGet, key, name, "").RequireStatus(t, status)
	head := f.download(t, http.MethodHead, key, name, "").RequireStatus(t, status)
	harness.Equal(t, "HEAD body", string(head.Body), "")
	for _, header := range []string{"ETag", "Cache-Control", "Content-Type"} {
		harness.Equal(t, "HEAD "+header, head.Header.Get(header), got.Header.Get(header))
	}
}

func (f *suite) head(t *testing.T) {
	tn := f.newProject(t, "download-head")
	p := f.create(t, tn.ProjectID, nameOfAnswer, "one")
	f.publish(t, tn, p.ID, variant{1, 100})
	f.assertHead(t, tn.Secret, nameOfAnswer, http.StatusOK)
	f.assertHead(t, tn.Secret, "unknown", http.StatusNotFound)
	f.assertHead(t, "", nameOfAnswer, http.StatusUnauthorized)
}

func (f *suite) notFound(t *testing.T) {
	tn := f.newProject(t, "download-none")
	staging := harness.SeedEnvironment(t, tn, "download-none-staging")
	other := f.newProject(t, "download-none-other")
	f.create(t, tn.ProjectID, "never-published", "one")
	elsewhere := f.create(t, tn.ProjectID, "published-elsewhere", "one")
	f.publish(t, staging, elsewhere.ID, variant{1, 100})
	foreign := f.create(t, other.ProjectID, "of-another-project", "one")
	f.publish(t, other, foreign.ID, variant{1, 100})
	for _, c := range []struct{ name, prompt string }{
		{"unknown name", "unknown"},
		{"never published", "never-published"},
		{"published in another environment only", "published-elsewhere"},
		{"prompt of another project", "of-another-project"},
		{"upper case", "Never-Published"},
		{"leading dash", "-answer"},
		{"a space", "an%20swer"},
		{"an encoded slash", "an%2Fswer"},
		{"129 characters", strings.Repeat("n", 129)},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := f.download(t, http.MethodGet, tn.Secret, c.prompt, "").RequireStatus(t, http.StatusNotFound)
			harness.AssertJSONEqual(t, "404 body", any(r.Map(t)), `{"code": 5, "message": "prompt not found"}`)
		})
	}
}

// assertRefused checks the 401 of the key routes, whatever the method and the entity tag.
func (f *suite) assertRefused(t *testing.T, key, ifNoneMatch string) {
	t.Helper()
	r := f.download(t, http.MethodGet, key, nameOfAnswer, ifNoneMatch).RequireStatus(t, http.StatusUnauthorized)
	harness.AssertJSONEqual(t, "401 body", any(r.Map(t)), `{"code": 16, "message": "unauthenticated"}`)
	harness.Equal(t, "WWW-Authenticate", r.Header.Get("WWW-Authenticate"), "Bearer")
	f.download(t, http.MethodHead, key, nameOfAnswer, ifNoneMatch).RequireStatus(t, http.StatusUnauthorized)
}

func (f *suite) refusedKeys(t *testing.T) {
	tn := f.newProject(t, "download-keys")
	p := f.create(t, tn.ProjectID, nameOfAnswer, "one")
	f.publish(t, tn, p.ID, variant{1, 100})
	keys := harness.ProjectsPath + "/" + tn.ProjectID + "/environments/" + tn.EnvironmentID + "/api-keys"
	minted := harness.MintAPIKey(t, f.s, f.owner(), tn.ProjectID, tn.EnvironmentID, "revoked-later")
	tag := f.assertServed(t, minted.Secret,
		downloaded{nameOfAnswer, liveSeed(t, p.ID, tn), []served{{1, 100, "one"}}})
	harness.API(t, f.s, f.owner(), http.MethodPost, keys+"/"+minted.ID+"/revoke", map[string]any{}).
		RequireStatus(t, http.StatusOK)
	for _, c := range []struct{ name, key, ifNoneMatch string }{
		{"no key", "", ""},
		{"malformed key", "ctx_zzzz", ""},
		{"unknown key", "ctx_deadbeef_" + strings.Repeat("A", 43), ""},
		{"revoked key", minted.Secret, ""},
		{"revoked key with the current tag", minted.Secret, tag},
	} {
		t.Run(c.name, func(t *testing.T) { f.assertRefused(t, c.key, c.ifNoneMatch) })
	}
}

func (f *suite) archivedServes(t *testing.T) {
	tn := f.newProject(t, "download-archived")
	p := f.create(t, tn.ProjectID, nameOfAnswer, "one")
	f.publish(t, tn, p.ID, variant{1, 100})
	want := downloaded{nameOfAnswer, liveSeed(t, p.ID, tn), []served{{1, 100, "one"}}}
	tag := f.assertServed(t, tn.Secret, want)
	f.patch(t, tn.ProjectID, p.ID, map[string]any{"archived": true})
	harness.Equal(t, "tag once archived", f.assertServed(t, tn.Secret, want), tag)
	f.assertNotModified(t, tn.Secret, tag)
}

func (f *suite) writesNothing(t *testing.T) {
	tn := f.newProject(t, "download-quiet")
	p := f.create(t, tn.ProjectID, nameOfAnswer, "one")
	f.publish(t, tn, p.ID, variant{1, 100})
	before := harness.SnapshotWorld(t, f.w)
	tag := f.download(t, http.MethodGet, tn.Secret, nameOfAnswer, "").RequireStatus(t, http.StatusOK).Header.Get("ETag")
	f.assertNotModified(t, tn.Secret, tag)
	f.download(t, http.MethodHead, tn.Secret, nameOfAnswer, "").RequireStatus(t, http.StatusOK)
	f.download(t, http.MethodGet, tn.Secret, "unknown", "").RequireStatus(t, http.StatusNotFound)
	// a write made in the background would arrive after the answer
	time.Sleep(300 * time.Millisecond)
	before.AssertUnchanged(t, f.w)
}

// awaitUse waits for the last use of the key: it is written after the answer.
func awaitUse(t *testing.T, key harness.Tenant) string {
	t.Helper()
	return harness.Eventually(t, 10*time.Second, func() (string, bool) {
		used := harness.IngestKeyOf(t, key).LastUsedAt
		if used == nil {
			return "", false
		}
		return *used, true
	})
}

func (f *suite) marksUse(t *testing.T) {
	tn := f.newProject(t, "download-used")
	p := f.create(t, tn.ProjectID, nameOfAnswer, "one")
	f.publish(t, tn, p.ID, variant{1, 100})

	revoked := tn
	minted := harness.MintAPIKey(t, f.s, f.owner(), tn.ProjectID, tn.EnvironmentID, "revoked-unused")
	revoked.KeyID = minted.ID
	keys := harness.ProjectsPath + "/" + tn.ProjectID + "/environments/" + tn.EnvironmentID + "/api-keys"
	harness.API(t, f.s, f.owner(), http.MethodPost, keys+"/"+minted.ID+"/revoke", map[string]any{}).
		RequireStatus(t, http.StatusOK)
	f.assertRefused(t, minted.Secret, "")
	// the known prefix of the active key with another secret
	f.assertRefused(t, tn.Secret[:12]+"_"+strings.Repeat("A", 43), "")
	time.Sleep(300 * time.Millisecond)
	harness.Equal(t, "last use of a revoked key", harness.IngestKeyOf(t, revoked).LastUsedAt, (*string)(nil))
	harness.Equal(t, "last use after a wrong secret", harness.IngestKeyOf(t, tn).LastUsedAt, (*string)(nil))

	f.download(t, http.MethodGet, tn.Secret, nameOfAnswer, "").RequireStatus(t, http.StatusOK)
	used := awaitUse(t, tn)
	f.download(t, http.MethodGet, tn.Secret, nameOfAnswer, "").RequireStatus(t, http.StatusOK)
	f.assertRefused(t, tn.Secret[:12]+"_"+strings.Repeat("A", 43), "")
	time.Sleep(300 * time.Millisecond)
	harness.Equal(t, "last use within the same minute", awaitUse(t, tn), used)
}
