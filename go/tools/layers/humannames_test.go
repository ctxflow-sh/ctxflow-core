package layers

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

// TestHumanNames covers each rule of HumanNames with positive and negative cases; see testdata/src/humannames.
func TestHumanNames(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), HumanNames,
		"humannames/names", "humannames/files", "humannames/comments", "humannames/chars")
}
