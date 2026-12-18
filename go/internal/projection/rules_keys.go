package projection

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
)

// artifactRef is an artifact version a step names: its identity `(kind, ref)` and what tells its version (label, else
// hash). kind is `document`, `chunk`, `record`, a kind a client declared, or "" for a plain value, matched at read
// time. The reference is server/trace/types.ts (`ArtifactRefDraft`) and keys.ts.
type artifactRef struct {
	Kind string
	// Ref is the id; boundRef bounds it, so it is the stored `artifact_ref`.
	Ref          string
	VersionLabel *string
	Hash         *string
	// Slot is the place in the list the span declared, empty ids included (a generic step; the position of a pair of
	// an explicit derivation); -1 for the artifacts of an `ingest.*` span, whose lists have no gaps.
	Slot int
}

// boundRef is the artifact reference with every text that is part of an index bounded: the id (as `span_artifact_ref`
// stores it), the kind (a client declares it) and the hash and label of the version.
func boundRef(r artifactRef) artifactRef {
	r.Kind = boundKey(r.Kind)
	r.Ref = boundKey(r.Ref)
	if r.Hash != nil {
		r.Hash = ptrx.To(boundKey(*r.Hash))
	}
	if r.VersionLabel != nil {
		r.VersionLabel = ptrx.To(boundKey(*r.VersionLabel))
	}
	return r
}
