package layers

import (
	"github.com/golangci/plugin-module-register/register"
	"golang.org/x/tools/go/analysis"
)

func init() {
	register.Plugin("layers", newPlugin)
}

type plugin struct{}

func newPlugin(any) (register.LinterPlugin, error) { return plugin{}, nil }

// BuildAnalyzers returns the analyzer that golangci-lint runs.
func (plugin) BuildAnalyzers() ([]*analysis.Analyzer, error) {
	return []*analysis.Analyzer{Analyzer}, nil
}

// GetLoadMode asks for type information: the rules resolve calls and types.
func (plugin) GetLoadMode() string { return register.LoadModeTypesInfo }
