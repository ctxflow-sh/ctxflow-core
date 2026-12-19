package harness

// RenewIDs is an IngestOptions.Transform that gives the spans of a request new ids with the same content otherwise
// (a new set of traces): prefix replaces the first 4 hex digits of every trace, span and parent id. The spans of the
// trace keep, when keep is not empty, keep their ids.
func RenewIDs(prefix, keep string) func(body any) {
	fresh := func(span map[string]any, key string) {
		if id, ok := span[key].(string); ok && len(id) > 4 {
			span[key] = prefix + id[4:]
		}
	}
	return func(body any) {
		for _, span := range requestSpans(body) {
			if keep != "" && span["traceId"] == keep {
				continue
			}
			for _, key := range []string{"traceId", "spanId", "parentSpanId"} {
				fresh(span, key)
			}
		}
	}
}

// requestSpans lists the spans of a decoded OTLP/JSON request (the objects, so that a caller can change them in place).
func requestSpans(body any) []map[string]any {
	var spans []map[string]any
	for _, rs := range objects(body, "resourceSpans") {
		for _, ss := range objects(rs, "scopeSpans") {
			spans = append(spans, objects(ss, "spans")...)
		}
	}
	return spans
}

// objects is the list of objects under key of a decoded JSON object; anything else is an empty list.
func objects(v any, key string) []map[string]any {
	obj, _ := v.(map[string]any)
	list, _ := obj[key].([]any)
	var out []map[string]any
	for _, item := range list {
		if o, ok := item.(map[string]any); ok {
			out = append(out, o)
		}
	}
	return out
}

// FixtureSpans lists the spans of a decoded OTLP/JSON request as objects that a Transform may change in place.
func FixtureSpans(body any) []map[string]any { return requestSpans(body) }
