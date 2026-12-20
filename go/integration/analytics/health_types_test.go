//go:build integration

package analytics

import (
	"encoding/json"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// figure is one figure of the Health read: a status, a value that is null when the status is "unavailable", and the reason.
type figure struct {
	Status string          `json:"status"`
	Value  json.RawMessage `json:"value"`
	Reason string          `json:"reason"`
}

// isNull reports whether the figure has no value.
func (f figure) isNull() bool { return string(f.Value) == "null" }

// figureValue decodes the value of the figure into a T.
func figureValue[T any](t testing.TB, f figure) T {
	t.Helper()
	var v T
	harness.DecodeJSON(t, string(f.Value), &v)
	return v
}

// health is the part of GET .../health that the tests read.
type health struct {
	Data struct {
		Ingest struct {
			LastReceived struct {
				Agent     *string `json:"agent"`
				Ingestion *string `json:"ingestion"`
			} `json:"lastReceived"`
			Received   figure `json:"received"`
			Rejections figure `json:"rejections"`
		} `json:"ingest"`
		Pipelines struct {
			Duration   figure `json:"duration"`
			FailedRuns figure `json:"failedRuns"`
			LastRuns   figure `json:"lastRuns"`
			NotThrough figure `json:"notThrough"`
			Runs       figure `json:"runs"`
		} `json:"pipelines"`
		Artifacts struct {
			Chunks           figure `json:"chunks"`
			Created          figure `json:"created"`
			DocumentsUpdated figure `json:"documentsUpdated"`
		} `json:"artifacts"`
		Freshness figure `json:"freshness"`
	} `json:"data"`
}

// ratio is a numerator over a denominator.
type ratio struct {
	Numerator   int `json:"numerator"`
	Denominator int `json:"denominator"`
}

// healthOf reads GET .../health over the recent window.
func healthOf(t testing.TB, s *harness.Server, cred harness.Credential, tenant harness.Tenant) health {
	t.Helper()
	return harness.OK[health](t, harness.Get(t, s, cred, tenant.API()+"/health?"+harness.RecentWindow()))
}
