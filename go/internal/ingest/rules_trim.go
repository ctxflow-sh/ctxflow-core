package ingest

import (
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// An attribute the core does not know or that is over a limit is left out and counted, never a reason to refuse the
// request. The limits follow the OTel SDK defaults where there is one; the body size cap stays a 413.

// trimmed is a list with the attributes left out taken off, and how many were.
type trimmed struct {
	kept    []KeyValue
	dropped int
}

// residentIgnoredKeys are the keys a resource never keeps: a resource is stored once and shared by many spans, so it
// cannot be erased for one user. `user.id` and `enduser.id` belong on the span.
var resourceIgnoredKeys = map[string]struct{}{"user.id": {}, "enduser.id": {}}

// isUnknownKey is true for a `ctxflow.*` key the semantic conventions do not declare, or a `ctxflow_core.*` key:
// that namespace is the core's own (derived hashes) and a producer never sets it.
func isUnknownKey(key string) bool {
	return !semconv.ValidAttributeName(key) || strings.HasPrefix(strings.ToLower(key), "ctxflow_core.")
}

// trimKeys leaves out, before any other check, the keys of dropKeys (counted as unknown_key), the unknown
// `ctxflow.*` keys, the `ctxflow_core.*` keys and the keys longer than keyChars.
func trimKeys(list []KeyValue, tally *Tally, dropKeys map[string]struct{}) trimmed {
	kept := make([]KeyValue, 0, len(list))
	for _, a := range list {
		if _, drop := dropKeys[a.Key]; drop {
			tally.leave(causeResourceUser, a.Key, 1)
			continue
		}
		if isUnknownKey(a.Key) {
			tally.leave(causeUnknownKey, a.Key, 1)
			continue
		}
		if wire.UTF16Len(a.Key) > keyChars {
			tally.leave(causeLongKey, a.Key, 1)
			continue
		}
		kept = append(kept, a)
	}
	return trimmed{kept: kept, dropped: len(list) - len(kept)}
}

// isIndexedKey is true for a key with a numeric segment (`retrieval.documents.3.document.id`): one member of a list that
// a client writes as an attribute per member.
func isIndexedKey(key string) bool {
	for segment := range strings.SplitSeq(key, ".") {
		if segment != "" && strings.Trim(segment, "0123456789") == "" {
			return true
		}
	}
	return false
}

// capCount keeps attributesPerList attributes: the first ones that are no member of a list, then the first members, in
// the order received. So a long list never takes the place of what says the kind of the span. It runs after the content
// check, the text split and the semantic conventions, so content past the cap is still refused (or stored as text) and
// every known value checked.
func capCount(list []KeyValue, tally *Tally) trimmed {
	if len(list) <= attributesPerList {
		return trimmed{kept: list}
	}
	single := 0
	for _, a := range list {
		if !isIndexedKey(a.Key) {
			single++
		}
	}
	single = min(single, attributesPerList)
	members := attributesPerList - single
	kept := make([]KeyValue, 0, attributesPerList)
	for _, a := range list {
		room := &single
		if isIndexedKey(a.Key) {
			room = &members
		}
		if *room == 0 {
			tally.leave(causeAttributeCount, a.Key, 1)
			continue
		}
		*room--
		kept = append(kept, a)
	}
	return trimmed{kept: kept, dropped: len(list) - len(kept)}
}

// fits is true when no string of v is over valueChars and no list over listItems.
func fits(v *AnyValue) bool {
	if v == nil {
		return true
	}
	if v.String != nil {
		return wire.UTF16Len(*v.String) <= valueChars
	}
	if v.Bytes != nil {
		return v.Bytes.Chars <= valueChars
	}
	var items []*AnyValue
	var entries []KeyValue
	if v.Array != nil {
		items = v.Array.Values
	}
	if v.KvList != nil {
		entries = v.KvList.Values
	}
	if len(items) > listItems || len(entries) > listItems {
		return false
	}
	for _, item := range items {
		if !fits(item) {
			return false
		}
	}
	for _, e := range entries {
		if wire.UTF16Len(e.Key) > keyChars || !fits(e.Value) {
			return false
		}
	}
	return true
}

// trimValues leaves out the attributes whose value is over valueChars or listItems. It runs on what the ledger keeps,
// after the content check and the text split, so content is never dropped here when it would have been refused.
func trimValues(list []KeyValue, tally *Tally) trimmed {
	kept := make([]KeyValue, 0, len(list))
	for _, a := range list {
		if fits(a.Value) {
			kept = append(kept, a)
			continue
		}
		tally.leave(causeValueSize, a.Key, 1)
	}
	return trimmed{kept: kept, dropped: len(list) - len(kept)}
}
