package ingest

import (
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// The count of what the ingest left out (attributes, and evaluation results that gave no score): per request, pending in the process, and as stored in
// environment.ignored_attributes (one bucket per UTC day, the last IgnoredDays days).

// Reasons an attribute is left out.
const (
	ReasonUnknownKey = "unknown_key"
	ReasonOverLimit  = "over_limit"
	// ReasonUnusableEvaluation counts the evaluation results that gave no score; the key says why.
	ReasonUnusableEvaluation = "unusable_evaluation"
)

var reasons = []string{ReasonUnknownKey, ReasonOverLimit, ReasonUnusableEvaluation}

const (
	// maxTallyKeys is the most distinct keys a tally keeps per reason; past it, only the count grows.
	maxTallyKeys = 32
	// maxStoredKeys is the most keys a stored day keeps per reason (the most frequent).
	maxStoredKeys = 20
	// maxShownKey is the most characters of a key that are kept: keys are attacker-chosen.
	maxShownKey = 120
	// IgnoredDays is how many days the ignored attributes are counted over.
	IgnoredDays = 7
)

// Tally is the attributes left out, per reason, with the count of each key (bounded).
type Tally struct {
	counts map[string]int64
	keys   map[string]map[string]int64
	// left is the count per cause of one request, for its answer. Merge does not carry it.
	left LeftOut
}

// NewTally returns a tally with nothing counted.
func NewTally() *Tally {
	t := &Tally{counts: map[string]int64{}, keys: map[string]map[string]int64{}}
	for _, r := range reasons {
		t.keys[r] = map[string]int64{}
	}
	return t
}

// Total is the attributes counted, all reasons.
func (t *Tally) Total() int64 {
	var total int64
	for _, reason := range reasons {
		total += t.counts[reason]
	}
	return total
}

var (
	unknownKeyShape = regexp.MustCompile(`^ctxflow\.[a-z0-9_.]+$`)
	printableASCII  = regexp.MustCompile(`^[\x20-\x7e]*$`)
)

const unknownKeyPlaceholder = "ctxflow.<unprintable or invalid>"

// shownKey is the key as it is counted. An unknown key: itself when it has the shape of a registry key and at most
// maxShownKey characters, else a placeholder (a key name can carry data). Any other key: printable ASCII cut to
// maxShownKey, else a placeholder.
func shownKey(reason, key string) string {
	if reason == ReasonUnknownKey {
		if unknownKeyShape.MatchString(key) && wire.UTF16Len(key) <= maxShownKey {
			return key
		}
		return unknownKeyPlaceholder
	}
	if !printableASCII.MatchString(key) {
		return "(non-printable key)"
	}
	if len(key) > maxShownKey {
		return key[:maxShownKey] + "..."
	}
	return key
}

// leave counts `count` items left out for a cause; key names them in the stored tally, when the cause has one.
func (t *Tally) leave(c cause, key string, count int64) {
	t.left[c] += count
	if reason := c.reason(); reason != "" {
		t.add(reason, key, count)
	}
}

// add counts `count` attributes with `key` left out for `reason`.
func (t *Tally) add(reason, key string, count int64) {
	t.counts[reason] += count
	shown := shownKey(reason, key)
	keys := t.keys[reason]
	if known, ok := keys[shown]; ok {
		keys[shown] = known + count
	} else if len(keys) < maxTallyKeys {
		keys[shown] = count
	}
}

// Merge adds from to t. Counts of keys that from could not list stay in the total.
func (t *Tally) Merge(from *Tally) {
	for _, reason := range reasons {
		var listed int64
		for _, c := range from.keys[reason] {
			listed += c
		}
		for _, k := range sortedKeys(from.keys[reason]) {
			t.add(reason, k, from.keys[reason][k])
		}
		t.counts[reason] += from.counts[reason] - listed
	}
}

func sortedKeys(m map[string]int64) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// StoredReason is one reason of one stored day.
type StoredReason struct {
	Count int64            `json:"count"`
	Keys  map[string]int64 `json:"keys"`
}

// Stored is the value of environment.ignored_attributes.
type Stored struct {
	WrittenAt string                              `json:"writtenAt"`
	Days      map[string]map[string]*StoredReason `json:"days"`
}

const dayLayout = "2006-01-02"

// MergeStored is the stored value with tally added to the day of now: days before the period are dropped and each
// day keeps its maxStoredKeys most frequent keys per reason. A stored value that is malformed starts again.
func MergeStored(stored *Stored, tally *Tally, now time.Time) *Stored {
	since := now.UTC().AddDate(0, 0, -(IgnoredDays - 1)).Format(dayLayout)
	days := map[string]map[string]*StoredReason{}
	if stored != nil {
		for day, bucket := range stored.Days {
			if day >= since {
				days[day] = bucket
			}
		}
	}
	today := now.UTC().Format(dayLayout)
	bucket := days[today]
	if bucket == nil {
		bucket = map[string]*StoredReason{}
	}
	for _, reason := range reasons {
		if tally.counts[reason] == 0 {
			continue
		}
		bucket[reason] = addReason(bucket[reason], tally.counts[reason], tally.keys[reason])
	}
	days[today] = bucket
	return &Stored{WrittenAt: wire.ISO(now), Days: days}
}

// addReason is a stored reason with count and keys added, bounded to the most frequent keys.
func addReason(day *StoredReason, count int64, added map[string]int64) *StoredReason {
	keys := map[string]int64{}
	var total int64
	if day != nil {
		total = day.Count
		maps.Copy(keys, day.Keys)
	}
	for k, c := range added {
		keys[k] += c
	}
	return &StoredReason{Count: total + count, Keys: topEntries(keys, maxStoredKeys)}
}

// topEntries keeps the limit most frequent keys, ties by key order.
func topEntries(keys map[string]int64, limit int) map[string]int64 {
	names := make([]string, 0, len(keys))
	for k := range keys {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool {
		if keys[names[i]] != keys[names[j]] {
			return keys[names[i]] > keys[names[j]]
		}
		return strings.Compare(names[i], names[j]) < 0
	})
	if len(names) > limit {
		names = names[:limit]
	}
	out := make(map[string]int64, len(names))
	for _, k := range names {
		out[k] = keys[k]
	}
	return out
}
