package analytics

import (
	"regexp"
	"strconv"
	"time"
)

// DefaultWindow is the window of a view with no `from` and no `to`: the last 24 hours (as the trace reads).
const DefaultWindow = 24 * time.Hour

// windowCursorPattern is the window a paged read carries in its cursors when the API filled a bound: `w<fromMs>.<toMs>.`
// before the cursor of the position. The base64 of the position never holds a dot.
var windowCursorPattern = regexp.MustCompile(`^w(\d{1,16})\.(\d{1,16})\.`)

// defaultRange fills the bounds the caller left out: a missing `to` is now, a missing `from` is `to` minus DefaultWindow.
func defaultRange(q RangeQuery, now time.Time) RangeQuery {
	if q.To.IsZero() {
		q.To, q.defaulted = now.UTC().Truncate(time.Millisecond), true
	}
	if q.From.IsZero() {
		q.From, q.defaulted = q.To.Add(-DefaultWindow), true
	}
	return q
}

// windowCursor is the cursor of a position with the window it was read over.
func windowCursor(r Range, inner string) string {
	return "w" + strconv.FormatInt(r.From.UnixMilli(), 10) + "." + strconv.FormatInt(r.To.UnixMilli(), 10) + "." + inner
}

// splitWindowCursor is the window and the position of a cursor that carries one; ok is false for any other cursor.
func splitWindowCursor(cursor string) (r Range, inner string, ok bool) {
	m := windowCursorPattern.FindStringSubmatch(cursor)
	if m == nil {
		return Range{}, cursor, false
	}
	from, errFrom := strconv.ParseInt(m[1], 10, 64)
	to, errTo := strconv.ParseInt(m[2], 10, 64)
	if errFrom != nil || errTo != nil {
		return Range{}, cursor, false
	}
	return Range{From: time.UnixMilli(from).UTC(), To: time.UnixMilli(to).UTC()}, cursor[len(m[0]):], true
}

// rangeOf is the window of a read and the position of its cursor. A cursor that carries a window gives it to the bounds the
// caller left out and refuses a bound that is another; without one, the missing bounds default from now. As the trace
// reads, so that the pages of a read with no `from` and `to` are one window.
func rangeOf(q RangeQuery, cursor string, now time.Time) (RangeQuery, string, error) {
	carried, inner, ok := splitWindowCursor(cursor)
	if !ok {
		return defaultRange(q, now), cursor, nil
	}
	if (!q.From.IsZero() && !q.From.UTC().Truncate(time.Millisecond).Equal(carried.From)) ||
		(!q.To.IsZero() && !q.To.UTC().Truncate(time.Millisecond).Equal(carried.To)) {
		return q, cursor, validationAt("cursor", "the cursor is of another window")
	}
	q.defaulted = q.defaulted || q.From.IsZero() || q.To.IsZero()
	q.From, q.To = carried.From, carried.To
	return q, inner, nil
}
