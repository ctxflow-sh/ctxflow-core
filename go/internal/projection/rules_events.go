package projection

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// projectionVersion is the version of the code that writes `span` from the ledger: the compatibility table, the
// canonical step and the unpacker. Bump it when any of them changes what a span row holds. Chains already written
// carry this tag, so keep the value unless the rows change.
const projectionVersion = "7"

// ProjectionTag is `span_rebuild_cursor.projection_tag` of the running code. A chain written with another tag needs a
// full re-projection, which the rebuild does. It also changes with the content of the semconv the core was synced
// to (a short hash of the registry without its version number), so a release that only bumps the version keeps it.
var ProjectionTag = "span-projection@" + projectionVersion + "+semconv@" + semconv.ContentHash

// spanKind is the kind of the ledger events that have a span row; the others (resource, scope) have none.
const spanKind = "span"

// liveSpans are the events to project: the span events, without the tombstones of an end-user erasure (they have no
// payload), in seq order.
func liveSpans(events []eventRecord) []eventRecord {
	live := make([]eventRecord, 0, len(events))
	for _, e := range events {
		if e.Kind == spanKind && e.RedactedAt == nil {
			live = append(live, e)
		}
	}
	sort.Slice(live, func(i, j int) bool { return live[i].Seq < live[j].Seq })
	return live
}

// traceIDsOf are the distinct trace ids of the events.
func traceIDsOf(events []eventRecord) []string {
	seen := map[string]struct{}{}
	var ids []string
	for _, e := range events {
		if e.TraceID == nil {
			continue
		}
		if _, ok := seen[*e.TraceID]; !ok {
			seen[*e.TraceID] = struct{}{}
			ids = append(ids, *e.TraceID)
		}
	}
	return ids
}

// withoutErased drops the events of the traces of a pending erasure, which stay hidden.
func withoutErased(events []eventRecord, erased map[string]struct{}) []eventRecord {
	kept := events[:0:0]
	for _, e := range events {
		if _, hidden := erased[ptrx.Or(e.TraceID)]; e.TraceID == nil || !hidden {
			kept = append(kept, e)
		}
	}
	return kept
}

// decodedEvent is a span event with its payload read.
type decodedEvent struct {
	record  eventRecord
	payload eventPayload
}

// decodeEvents reads the payloads of span events.
func decodeEvents(events []eventRecord) ([]decodedEvent, error) {
	out := make([]decodedEvent, len(events))
	for i, e := range events {
		out[i].record = e
		if err := json.Unmarshal(e.Payload, &out[i].payload); err != nil {
			return nil, fmt.Errorf("projection: payload of seq %d: %w", e.Seq, err)
		}
	}
	return out, nil
}

// hashesOf are the distinct resource and scope content hashes the events name.
func hashesOf(events []decodedEvent) (resources, scopes []string) {
	seenResource, seenScope := map[string]struct{}{}, map[string]struct{}{}
	for _, e := range events {
		if _, ok := seenResource[e.payload.ResourceHash]; !ok {
			seenResource[e.payload.ResourceHash] = struct{}{}
			resources = append(resources, e.payload.ResourceHash)
		}
		if _, ok := seenScope[e.payload.ScopeHash]; !ok {
			seenScope[e.payload.ScopeHash] = struct{}{}
			scopes = append(scopes, e.payload.ScopeHash)
		}
	}
	return resources, scopes
}

// metadataRead is the resources and scopes of a batch already decoded, by content hash.
type metadataRead struct {
	resources map[string]*Attributes
	scopes    map[string]scopePayload
}

// resource is the attributes of the resource with a hash, decoded from raw the first time it is asked for. The spans
// that name it share them: do not write to them.
func (m metadataRead) resource(hash string, raw []byte) (*Attributes, error) {
	if attributes, ok := m.resources[hash]; ok {
		return attributes, nil
	}
	var payload resourcePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	m.resources[hash] = newAttributes(payload.Attributes)
	return m.resources[hash], nil
}

// scope is the scope with a hash, decoded from raw the first time it is asked for.
func (m metadataRead) scope(hash string, raw []byte) (scopePayload, error) {
	if scope, ok := m.scopes[hash]; ok {
		return scope, nil
	}
	var payload scopePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return scopePayload{}, err
	}
	m.scopes[hash] = payload
	return payload, nil
}

// buildProjected projects the events with the resources and scopes they name (by content hash, as the repo read them).
func buildProjected(c chain, events []decodedEvent, resources, scopes map[string][]byte) ([]projected, error) {
	out := make([]projected, 0, len(events))
	read := metadataRead{resources: map[string]*Attributes{}, scopes: map[string]scopePayload{}}
	for _, e := range events {
		rawResource, rawScope := resources[e.payload.ResourceHash], scopes[e.payload.ScopeHash]
		if rawResource == nil || rawScope == nil {
			return nil, fmt.Errorf("projection: missing metadata of seq %d", e.record.Seq)
		}
		resource, err := read.resource(e.payload.ResourceHash, rawResource)
		if err != nil {
			return nil, fmt.Errorf("projection: resource of seq %d: %w", e.record.Seq, err)
		}
		scope, err := read.scope(e.payload.ScopeHash, rawScope)
		if err != nil {
			return nil, fmt.Errorf("projection: scope of seq %d: %w", e.record.Seq, err)
		}
		out = append(out, project(c, e.record.Seq, e.record.ReceivedAt.Truncate(time.Millisecond), e.payload, resource, scope))
	}
	return out, nil
}
