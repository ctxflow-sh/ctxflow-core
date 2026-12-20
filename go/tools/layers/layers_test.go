package layers

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

// TestAnalyzer has one case per bypass the rules close; see testdata/src.
func TestAnalyzer(t *testing.T) {
	if err := Analyzer.Flags.Set("module", "ctxflow"); err != nil {
		t.Fatal(err)
	}
	analysistest.Run(t, analysistest.TestData(), Analyzer,
		"ctxflow/internal/projects", "ctxflow/internal/projects/ee", "ctxflow/internal/other", "ctxflow/pkg/outside", "ctxflow/internal/platform/api", "ctxflow/internal/platform/slicesx", "ctxflow/internal/helpers")
}
