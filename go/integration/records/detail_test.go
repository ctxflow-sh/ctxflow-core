//go:build integration

// Package records tests the record reads of the API: the detail of one record, with the writes of its versions paged by
// keyset. Written from the API spec (go/openapi.json).
package records

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// recordDetail is the part of the record detail that the tests read.
type recordDetail struct {
	Summary *struct {
		WriteCount    int     `json:"writeCount"`
		LastWrittenAt *string `json:"lastWrittenAt"`
	} `json:"summary"`
	Versions struct {
		Items []struct {
			Span *struct {
				TraceRef string `json:"traceRef"`
				SpanRef  string `json:"spanRef"`
			} `json:"span"`
			Version   string `json:"version"`
			WrittenAt string `json:"writtenAt"`
		} `json:"items"`
		NextCursor *string `json:"nextCursor"`
	} `json:"versions"`
}

// write is a data.write of version version of the record crm/id, ended at the time of the day 2026-11-20 (plus micros
// microseconds). The scenario is in the past: the first version of the reader refused writes after now.
func write(label int, id, version, clock string, micros int) harness.PipelineSpan {
	return harness.PipelineSpan{
		Name: "data.write", Service: "crm-sync", Trace: 100 + label, Span: 200 + label, At: "2026-11-20T" + clock + "Z", AtMicros: micros,
		Record: &harness.PipelineRecord{Source: "crm", IDs: []string{id}, Versions: []string{version}},
	}
}

// recordPath is the detail route of the record crm/c1.
func recordPath(tenant harness.Tenant, query string) string {
	return "/api/v1/environments/" + tenant.EnvironmentID + "/data/record?source=crm&id=c1" + query
}

func TestRecordDetail(t *testing.T) {
	s := harness.StartServer(t)
	t.Run("pages through the writes with a small limit: none skipped, none repeated, ties on the write time included",
		func(t *testing.T) { pagesThroughWrites(t, s) })
	t.Run("refuses a cursor of the old offset format with a 400", func(t *testing.T) { refusesOffsetCursor(t, s) })
}

// readPages reads every page of the record c1 with the limit and returns the pages in order.
func readPages(t *testing.T, s *harness.Server, owner harness.Credential, tenant harness.Tenant, limit, maxPages int) []recordDetail {
	t.Helper()
	var pages []recordDetail
	cursor := ""
	for {
		query := "&limit=" + strconv.Itoa(limit)
		if cursor != "" {
			query += "&cursor=" + cursor
		}
		page := harness.GetJSON[recordDetail](t, s, owner, recordPath(tenant, query))
		if len(page.Versions.Items) > limit {
			t.Fatalf("limit %d: a page of %d items", limit, len(page.Versions.Items))
		}
		pages = append(pages, page)
		if page.Versions.NextCursor == nil {
			return pages
		}
		cursor = *page.Versions.NextCursor
		if len(pages) >= maxPages {
			t.Fatalf("limit %d: more than %d pages", limit, maxPages)
		}
	}
}

func pagesThroughWrites(t *testing.T, s *harness.Server) {
	tenant := harness.SeedTenant(t, "rt-record-pages")
	owner := harness.Credential{Cookie: harness.SeedSession(t, tenant)}
	// Nine writes of crm/c1, sent out of time order, one request each. Three share the exact microsecond (08:20:00.000000),
	// two share 08:20:00.000005 and two share 08:30:00.
	writes := []harness.PipelineSpan{
		write(5, "c1", "v5", "08:20:00", 0), write(8, "c1", "v8", "08:30:00", 0), write(1, "c1", "v1", "08:00:00", 0),
		write(7, "c1", "v7", "08:20:00", 5), write(3, "c1", "v3", "08:20:00", 0), write(9, "c1", "v9", "08:30:00", 0),
		write(2, "c1", "v2", "08:10:00", 0), write(6, "c1", "v6", "08:20:00", 5), write(4, "c1", "v4", "08:20:00", 0),
		// Another record of the same source: it never shows in the pages of c1.
		write(10, "c2", "x1", "08:25:00", 0), write(11, "c2", "x2", "08:26:00", 0),
	}
	for _, w := range writes {
		harness.IngestOK(t, s, tenant.Secret, harness.PipelineBody(w))
	}
	expected := []string{"v1", "v2", "v3", "v4", "v5", "v6", "v7", "v8", "v9"}

	for _, limit := range []int{2, 4} {
		assertPages(t, readPages(t, s, owner, tenant, limit, len(expected)), limit, expected)
	}
}

// writesOf lists the versions, spans and write times of the pages, in the order they were read.
func writesOf(t *testing.T, pages []recordDetail) (versions, spans, times []string) {
	t.Helper()
	for _, page := range pages {
		for _, w := range page.Versions.Items {
			span := harness.Deref(t, w.Span, "span of a write")
			versions, spans, times = append(versions, w.Version), append(spans, span.TraceRef+"/"+span.SpanRef), append(times, w.WrittenAt)
		}
	}
	return versions, spans, times
}

// assertPages checks the pages that a read with the limit gave: the count, every write once, newest first, and the
// summary on the first page only.
func assertPages(t *testing.T, pages []recordDetail, limit int, expected []string) {
	t.Helper()
	if want := (len(expected) + limit - 1) / limit; len(pages) != want {
		t.Fatalf("limit %d: %d pages, want %d", limit, len(pages), want)
	}
	versions, spans, times := writesOf(t, pages)
	// None repeated (a write is its span) and none skipped (every version is there once).
	if got := len(slices.Compact(slices.Sorted(slices.Values(spans)))); got != len(expected) {
		t.Errorf("limit %d: %d distinct writes, want %d: %v", limit, got, len(expected), spans)
	}
	harness.Equal(t, fmt.Sprintf("limit %d: versions", limit), slices.Sorted(slices.Values(versions)), expected)
	// Newest first.
	newestFirst := slices.Sorted(slices.Values(times))
	slices.Reverse(newestFirst)
	harness.Equal(t, fmt.Sprintf("limit %d: write times", limit), times, newestFirst)
	// The facts come with the first page only.
	first := harness.Deref(t, pages[0].Summary, "summary of the first page")
	if first.WriteCount != len(expected) || first.LastWrittenAt == nil || *first.LastWrittenAt != times[0] {
		t.Errorf("limit %d: summary %+v, want %d writes, the last at %s", limit, first, len(expected), times[0])
	}
	for i, page := range pages[1:] {
		if page.Summary != nil {
			t.Errorf("limit %d: page %d carries a summary: %+v", limit, i+2, page.Summary)
		}
	}
}

func refusesOffsetCursor(t *testing.T, s *harness.Server) {
	tenant := harness.SeedTenant(t, "rt-record-cursor")
	owner := harness.Credential{Cookie: harness.SeedSession(t, tenant)}
	harness.IngestOK(t, s, tenant.Secret, harness.PipelineBody(write(1, "c1", "v1", "08:00:00", 0)))
	offset := base64.RawURLEncoding.EncodeToString([]byte(harness.JSON(t, []int64{2, time.Now().UnixMilli()})))
	harness.Get(t, s, owner, recordPath(tenant, "&cursor="+url.QueryEscape(offset))).RequireStatus(t, http.StatusBadRequest)
}
