package harness

import (
	"encoding/json"
	"reflect"
	"testing"
)

// JSONValue decodes JSON bytes into a generic value (objects as map[string]any, numbers as float64) and fails the test
// when they are not JSON.
func JSONValue(t testing.TB, raw []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, raw)
	}
	return v
}

// AssertJSONMatches fails unless got, a decoded JSON value, contains want, JSON text: an object of got has every key of
// want with a matching value (and may have more keys), an array has the same length with matching items, a scalar is
// equal. It is the check of "this part of the document is as expected".
func AssertJSONMatches(t testing.TB, what string, got any, want string) {
	t.Helper()
	if !jsonContains(got, JSONValue(t, []byte(want))) {
		gotText, _ := json.Marshal(got)
		t.Errorf("%s:\n got  %s\n want (as a subset) %s", what, gotText, want)
	}
}

// jsonContains reports whether got contains want (see AssertJSONMatches).
func jsonContains(got, want any) bool {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		return ok && objectContains(g, w)
	case []any:
		g, ok := got.([]any)
		return ok && arrayContains(g, w)
	}
	return reflect.DeepEqual(got, want)
}

func objectContains(got, want map[string]any) bool {
	for k, wv := range want {
		gv, present := got[k]
		if !present || !jsonContains(gv, wv) {
			return false
		}
	}
	return true
}

func arrayContains(got, want []any) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if !jsonContains(got[i], want[i]) {
			return false
		}
	}
	return true
}
