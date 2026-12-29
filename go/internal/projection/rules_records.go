package projection

import (
	"math"
	"strconv"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/operationaccess"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jsnum"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// The reader of the data record keys (`ctxflow.data.*`): the records a tool read, as `record` context items. A record is a
// source, an id and a version, never its content.

// recordID is an id the app declared: text as is, an integer in decimal; anything else is not an id.
func recordID(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		if operationaccess.JSTrim(v) == "" {
			return "", false
		}
		return v, true
	case float64:
		if jsnum.IsSafeInteger(v) && !math.IsInf(v, 0) {
			return strconv.FormatInt(int64(v), 10), true
		}
	}
	return "", false
}

// declaredRecord is a record a span declared: its valid id, its position in `record_ids` and its version, if any.
type declaredRecord struct {
	id       string
	position int
	version  *string
}

// declared is the records of a span by the data record keys.
type declared struct {
	source  string
	kind    *string
	records []declaredRecord
}

// jsonList is the members of a list attribute; ok is false when the key is absent or not a list.
func jsonList(a *Attributes, key string) ([]any, bool) {
	value, found := a.json(key)
	if !found {
		return nil, false
	}
	list, ok := value.([]any)
	return list, ok
}

// declaredVersions are the versions of the records by position; nil unless the list matches the ids in length.
func declaredVersions(a *Attributes, count int) []*string {
	raw, ok := jsonList(a, semconv.DataRecordVersions)
	if !ok || len(raw) != count {
		return nil
	}
	versions := make([]*string, len(raw))
	for i, v := range raw {
		if id, ok := recordID(v); ok {
			versions[i] = &id
		}
	}
	return versions
}

// declaredRecords is the records of a span by the data record keys, for readers and writers alike: one entry per valid id; a
// repeated id keeps its first position; versions by position only when the lists match in length. Nil when the span
// has no source or no list of ids.
func declaredRecords(a *Attributes) *declared {
	source, ok := a.str(semconv.DataSource)
	if !ok || operationaccess.JSTrim(source) == "" {
		return nil
	}
	ids, ok := jsonList(a, semconv.DataRecordIDs)
	if !ok {
		return nil
	}
	versions := declaredVersions(a, len(ids))
	out := &declared{source: source}
	if kind, ok := a.str(semconv.DataKind); ok && kind != "" {
		out.kind = &kind
	}
	seen := map[string]struct{}{}
	for position, raw := range ids {
		id, ok := recordID(raw)
		if !ok {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		var version *string
		if versions != nil {
			version = versions[position]
		}
		out.records = append(out.records, declaredRecord{id: id, position: position, version: version})
	}
	return out
}
