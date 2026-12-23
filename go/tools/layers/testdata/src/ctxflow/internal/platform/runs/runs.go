// Package runs is the stub of platform/runs.
package runs

// Registry is the stub of the run registry.
type Registry struct{}

// RegisterKind adds a kind of run.
func (r *Registry) RegisterKind(name string) {}

// Register is the package-level generic registration of a kind.
func Register[In, Cursor, Result any](r *Registry, name string) {}

// RegisterHistory registers the history of a kind.
func RegisterHistory(r *Registry, name string) {}
