//go:build integration

package semconv

import (
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The ingest stores every value whole. Data stored before that keeps the rows of the old size limits: at most 64 KiB of
// a value inline and at most 512 KiB of values per span, the rest without a value, both marked truncated. The API cannot
// create those rows any more, so the cases of cut data write them with SQL over an ingested turn.

// oldValueCap is how many bytes of one value the old limit kept.
const oldValueCap = 64 << 10

// storeAsOld rewrites the rows of one value of the turn as the old limits left them: one row with the first keep bytes of
// the value sent, or with no value when keep is 0, its full size and the truncated mark.
func (r ruleTurn) storeAsOld(t *testing.T, key, sent string, keep int) {
	t.Helper()
	var value *string
	if keep > 0 {
		// the cut never splits a character
		value = new(strings.ToValidUTF8(sent[:keep], ""))
	}
	rewritten := harness.Rows[string](t, `with old as (delete from span_text where environment_id = $1 and key = $2 returning *)
		insert into span_text (tenant_id, project_id, environment_id, seq, trace_id, span_id, started_at, location, position,
			key, value, bytes, truncated, received_at)
		select distinct on (location, position) tenant_id, project_id, environment_id, seq, trace_id, span_id, started_at,
			location, position, key, $3::text, $4::int, true, received_at from old
		returning key`, r.tenant.EnvironmentID, key, value, len(sent))
	harness.Equal(t, "rows written as old data of "+key, rewritten, []string{key})
}

// textKey is the key of the row of a value: an event value is stored under the attribute key, alone or after the event
// name.
func (r ruleTurn) textKey(t *testing.T, event, attribute string) string {
	t.Helper()
	keys := harness.Rows[string](t, `select distinct key from span_text where environment_id = $1 and key = any($2)`,
		r.tenant.EnvironmentID, []string{attribute, event + "." + attribute})
	return harness.Only(t, keys, "key of the value "+attribute)
}

// cutAsOld rewrites every attribute of a span (event "") or of an event that is over the old limit of a value and says how
// many there were.
func (r ruleTurn) cutAsOld(t *testing.T, event string, attrs []harness.KeyValue) int {
	t.Helper()
	cut := 0
	for _, attr := range attrs {
		key, _ := attr["key"].(string)
		value, _ := attr["value"].(map[string]any)
		text, _ := value["stringValue"].(string)
		if len(text) <= oldValueCap {
			continue
		}
		if event != "" {
			key = r.textKey(t, event, key)
		}
		r.storeAsOld(t, key, text, oldValueCap)
		cut++
	}
	return cut
}

// oldTurn is recentTurn stored as old data: every value over the old limit of a value is cut. At least one must be.
func (f *dialectSuite) oldTurn(t *testing.T, attrs []harness.KeyValue, events []any) ruleTurn {
	t.Helper()
	r := f.recentTurn(t, attrs, events)
	cut := r.cutAsOld(t, "", attrs)
	for _, event := range events {
		e, _ := event.(map[string]any)
		name, _ := e["name"].(string)
		list, _ := e["attributes"].([]harness.KeyValue)
		cut += r.cutAsOld(t, name, list)
	}
	if cut == 0 {
		t.Fatal("no value is over the old limit: the case has no cut data")
	}
	return r
}

// eachOldForm is eachForm over turns stored as old data.
func (f *dialectSuite) eachOldForm(t *testing.T, forms []inputForm, check func(*testing.T, ruleTurn)) {
	t.Helper()
	for _, form := range forms {
		t.Run(form.name, func(t *testing.T) {
			check(t, f.oldTurn(t, append([]harness.KeyValue{harness.Attribute("output.value", replied)}, form.attrs...), form.events))
		})
	}
}
