package ingest

import (
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// An attribute the core does not know or that is over a limit is left out and counted, never a reason to refuse the
// request. The body size cap stays a 413.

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
			tally.leave(causeResourceUser, a.Key)
			continue
		}
		if isUnknownKey(a.Key) {
			tally.leave(causeUnknownKey, a.Key)
			continue
		}
		if wire.UTF16Len(a.Key) > keyChars {
			tally.leave(causeLongKey, a.Key)
			continue
		}
		kept = append(kept, a)
	}
	return trimmed{kept: kept, dropped: len(list) - len(kept)}
}

// fits is true when no string of v is over valueChars and no key over keyChars.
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

// trimValues leaves out the attributes whose value holds a string over valueChars or a key over keyChars. It runs on what the ledger keeps,
// after the content check and the text split, so content is never dropped here when it would have been refused.
func trimValues(list []KeyValue, tally *Tally) trimmed {
	kept := make([]KeyValue, 0, len(list))
	for _, a := range list {
		if fits(a.Value) {
			kept = append(kept, a)
			continue
		}
		tally.leave(causeValueSize, a.Key)
	}
	return trimmed{kept: kept, dropped: len(list) - len(kept)}
}
