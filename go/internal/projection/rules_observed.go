package projection

import (
	"errors"
	"math"
	"regexp"
	"slices"
	"strconv"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// The `obs_*` columns: an observer event the span reports (`ctxflow.observe.index` or `ctxflow.observe.source`
// present), and the data source and kind of the records a span writes. Observer spans are deprecated (no producer
// since the edge observers were retired); they stay readable for data from earlier builds. An observer span that
// misses an attribute the event cannot do without, or has an invalid one, gives no event: the span keeps its other
// columns. The reference is server/trace/unpack-observed.ts.

// observedColumns are the `obs_*` columns of `span`.
type observedColumns struct {
	ObsKind          *string  `json:"obs_kind"`
	ObsOp            *string  `json:"obs_op"`
	ObsLevel         *string  `json:"obs_level"`
	ObsEventID       *string  `json:"obs_event_id"`
	ObsObservedAt    *string  `json:"obs_observed_at"`
	ObsSince         *string  `json:"obs_since"`
	ObsPollIntervalS *float64 `json:"obs_poll_interval_s"`
	ObsConfigVersion *string  `json:"obs_config_version"`
	ObsResync        *bool    `json:"obs_resync"`
	ObsVersion       *string  `json:"obs_version"`
	ObsIndexName     *string  `json:"obs_index_name"`
	ObsChunkID       *string  `json:"obs_chunk_id"`
	ObsTextHash      *string  `json:"obs_text_hash"`
	ObsSourceName    *string  `json:"obs_source_name"`
	ObsSourceID      *string  `json:"obs_source_id"`
	ObsSourceVersion *string  `json:"obs_source_version"`
	ObsSourceHash    *string  `json:"obs_source_hash"`
	ObsSourceKind    *string  `json:"obs_source_kind"`
	ObsEtag          *string  `json:"obs_etag"`
	ObsLastModified  *string  `json:"obs_last_modified"`
	ObsSize          *int64   `json:"obs_size"`
	ObsIDMode        *string  `json:"obs_id_mode"`
	ObsChunkerVer    *string  `json:"obs_chunker_version"`
	ObsEmbedModel    *string  `json:"obs_embed_model"`
	ObsDataSource    *string  `json:"obs_data_source"`
}

// errMalformed means an attribute of an observer span is missing or invalid.
var errMalformed = errors.New("malformed observer span")

// rfc3339 is a calendar date and time with an explicit offset (`Z` or `+hh:mm`), as the edge writes them.
var rfc3339 = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.(\d{1,9}))?(?:Z|[+-](\d{2}):(\d{2}))$`)

// validDate is `!Number.isNaN(new Date(value).getTime())` for a text that matches rfc3339: the engine of the
// reference takes any day from 1 to 31 in any month, an hour of 24 only as 24:00:00 (with a zero fraction), and an
// offset of up to 23:59.
func validDate(m []string) bool {
	num := func(i int) int {
		n, _ := strconv.Atoi(m[i])
		return n
	}
	month, day, hour, minute, second := num(2), num(3), num(4), num(5), num(6)
	if month < 1 || month > 12 || day < 1 || day > 31 || minute > 59 || second > 59 {
		return false
	}
	if hour > 24 || (hour == 24 && (minute != 0 || second != 0 || (m[7] != "" && !allZero(m[7])))) {
		return false
	}
	if m[8] != "" && (num(8) > 23 || num(9) > 59) {
		return false
	}
	return true
}

func allZero(s string) bool {
	for _, r := range s {
		if r != '0' {
			return false
		}
	}
	return true
}

// observedTime is an RFC 3339 attribute as the text Postgres reads; nil when absent; an error when present and invalid.
func observedTime(a *Attributes, key string) (*string, error) {
	value, ok := a.text(key)
	if !ok {
		return nil, nil
	}
	m := rfc3339.FindStringSubmatch(value)
	if m == nil || !validDate(m) {
		return nil, errMalformed
	}
	return &value, nil
}

func required(a *Attributes, key string) (string, error) {
	value, ok := a.text(key)
	if !ok {
		return "", errMalformed
	}
	return value, nil
}

func oneOf(a *Attributes, key string, allowed ...string) (*string, error) {
	value, err := required(a, key)
	if err != nil || !slices.Contains(allowed, value) {
		return nil, errMalformed
	}
	return &value, nil
}

// observedNumber is a number attribute that must pass valid; nil when absent, an error when present and not valid.
func observedNumber(a *Attributes, key string, valid func(float64) bool) (*float64, error) {
	if !a.has(key) {
		return nil, nil
	}
	n, ok := a.number(key)
	if !ok || !valid(n) {
		return nil, errMalformed
	}
	return &n, nil
}

// observedCommon sets the fields every observer event has.
func observedCommon(a *Attributes, c *observedColumns) error {
	observedAt, err := observedTime(a, semconv.ObserveObservedAt)
	if err != nil || observedAt == nil {
		return errMalformed
	}
	c.ObsObservedAt = observedAt
	if c.ObsOp, err = oneOf(a, semconv.ObserveOp, "insert", "update", "delete"); err != nil {
		return err
	}
	if c.ObsLevel, err = oneOf(a, semconv.ObserveLevel, "N1", "N2"); err != nil {
		return err
	}
	eventID, err := required(a, semconv.ObserveEventID)
	if err != nil {
		return err
	}
	c.ObsEventID = ptrx.To(boundKey(eventID))
	resync, _ := a.boolean(semconv.ObserveResync)
	c.ObsResync = &resync
	c.ObsVersion = a.textPtr(semconv.ObserveVersion)
	if c.ObsSince, err = observedTime(a, semconv.ObserveSince); err != nil {
		return err
	}
	if c.ObsPollIntervalS, err = observedNumber(a, semconv.ObservePollIntervalS, func(n float64) bool { return !math.IsInf(n, 0) && !math.IsNaN(n) && n > 0 }); err != nil {
		return err
	}
	c.ObsConfigVersion = a.textPtr(semconv.ObserveConfigVersion)
	return nil
}

func observedIndexEvent(a *Attributes, c *observedColumns) error {
	if err := observedCommon(a, c); err != nil {
		return err
	}
	c.ObsKind = ptrx.To("index_event")
	index, err := required(a, semconv.ObserveIndex)
	if err != nil {
		return err
	}
	chunk, err := required(a, semconv.ObserveChunkID)
	if err != nil {
		return err
	}
	c.ObsIndexName, c.ObsChunkID = ptrx.To(boundKey(index)), ptrx.To(boundKey(chunk))
	c.ObsTextHash = a.textPtr(semconv.ObserveTextHash)
	c.ObsSourceID = a.keyPtr(semconv.SourceID)
	c.ObsSourceVersion = a.textPtr(semconv.SourceVersion)
	c.ObsSourceHash = a.textPtr(semconv.SourceHash)
	c.ObsIDMode = a.textPtr(semconv.IDMode)
	c.ObsChunkerVer = a.textPtr(semconv.ChunkerVersion)
	c.ObsEmbedModel = a.textPtr(semconv.EmbedModel)
	return nil
}

func observedSourceEvent(a *Attributes, c *observedColumns) error {
	if err := observedCommon(a, c); err != nil {
		return err
	}
	c.ObsKind = ptrx.To("source_event")
	source, err := required(a, semconv.ObserveSource)
	if err != nil {
		return err
	}
	sourceID, err := required(a, semconv.SourceID)
	if err != nil {
		return err
	}
	c.ObsSourceName, c.ObsSourceID, c.ObsSourceKind = ptrx.To(boundKey(source)), ptrx.To(boundKey(sourceID)), ptrx.To("document")
	c.ObsSourceHash = a.textPtr(semconv.SourceHash)
	c.ObsEtag = a.textPtr(semconv.ObserveEtag)
	if c.ObsLastModified, err = observedTime(a, semconv.ObserveLastModified); err != nil {
		return err
	}
	size, err := observedNumber(a, semconv.ObserveSize, func(n float64) bool { return isSafeInteger(n) && n >= 0 })
	if err != nil {
		return err
	}
	if size != nil {
		c.ObsSize = ptrx.To(int64(*size))
	}
	return nil
}

// observedOf is the observer columns of a span: an index event when it carries `ctxflow.observe.index`, else a source
// event when it carries `ctxflow.observe.source`, else (a record write) only the kind. record is the data source of
// the records a write span wrote, when it wrote any.
func observedOf(a *Attributes, record *string, isRecordWrite bool) observedColumns {
	asIndex := a.has(semconv.ObserveIndex)
	if asIndex || a.has(semconv.ObserveSource) {
		var c observedColumns
		fill := observedSourceEvent
		if asIndex {
			fill = observedIndexEvent
		}
		if err := fill(a, &c); err != nil {
			return observedColumns{}
		}
		return c
	}
	if !isRecordWrite {
		return observedColumns{}
	}
	c := observedColumns{ObsKind: ptrx.To("record_write")}
	if record != nil {
		c.ObsSourceKind = ptrx.To("record")
		c.ObsDataSource = record
	}
	return c
}
