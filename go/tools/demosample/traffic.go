package main

import "fmt"

const (
	jobService    = "orders-sync-job"
	probeService  = "uptime-probe"
	portalService = "orders-portal"
)

// nightlySync builds the spans of the nightly synchronisation of one day: one trace, no turn.
type nightlySync struct {
	rng     *rng
	traceID string
	rootID  string
	cursor  float64
}

// child adds a span under the root that starts at the cursor and lasts ms; the cursor moves past it.
func (n *nightlySync) child(name string, a attrs, ms float64, errMsg string) span {
	kind := kindClient
	if _, isCall := a["ctxflow.call.protocol"]; !isCall {
		kind = kindInternal
	}
	s := span{
		service:      jobService,
		traceID:      n.traceID,
		spanID:       n.rng.hex(16),
		parentSpanID: n.rootID,
		name:         name,
		kind:         kind,
		startMs:      n.cursor,
		endMs:        n.cursor + ms,
		attrs:        a,
		errMsg:       errMsg,
	}
	n.cursor += ms + 15
	return s
}

// ms is a duration in whole milliseconds drawn from the random source.
func (n *nightlySync) ms(low, high int) float64 {
	return float64(n.rng.intIn(low, high))
}

// orderRecords is the write of the records the agent later reads.
func orderRecords(day int) attrs {
	versions := make([]string, len(orderPool))
	for i := range versions {
		versions[i] = fmt.Sprintf("rev-%d", day)
	}
	return attrs{
		"ctxflow.data.operation":       text("write"),
		"ctxflow.data.kind":            text("sql"),
		"ctxflow.data.source":          text("client.orders"),
		"ctxflow.data.record_ids":      textList(orderPool),
		"ctxflow.data.record_versions": textList(versions),
		"ctxflow.data.row_count":       whole(len(orderPool)),
	}
}

// nightlySyncSpans is the synchronisation at 02:00 of day.
func nightlySyncSpans(r *rng, day int) []span {
	n := &nightlySync{rng: r, traceID: r.hex(32), rootID: r.hex(16)}
	start := float64(day)*dayMs + 2*hourMs
	n.cursor = start + 20
	const erp = "erp.altamira.example"
	spans := []span{
		n.child("GET /api/v2/orders", httpCall(erp, "GET", "/api/v2/orders", 200, "/api/v2/orders"), n.ms(900, 1700), ""),
	}
	for range 3 {
		carrier := fmt.Sprintf("CAR-0%d", r.intIn(1, 9))
		spans = append(spans,
			n.child("GET /api/v2/carriers", httpCall(erp, "GET", "/api/v2/carriers/"+carrier, 200, "/api/v2/carriers/{id}"), n.ms(120, 380), ""))
	}
	spans = append(spans,
		n.child("SELECT orders", dbAttrs("SELECT", "orders"), n.ms(30, 90), ""),
		n.child("INSERT orders_snapshot", dbAttrs("INSERT", "orders_snapshot"), n.ms(180, 420), ""),
		n.child("data.write client.orders", orderRecords(day), n.ms(200, 520), ""),
	)
	// One night the notification endpoint fails; the job carries on.
	status, errMsg := 204, ""
	if day == 3 {
		status, errMsg = 500, "notification endpoint answered 500"
	}
	spans = append(spans,
		n.child("POST /hooks/orders-synced", httpCall("hooks.altamira.example", "POST", "/hooks/orders-synced", status, ""), n.ms(60, 140), errMsg))
	root := span{
		service: jobService,
		traceID: n.traceID,
		spanID:  n.rootID,
		name:    "orders.sync",
		kind:    kindInternal,
		startMs: start,
		endMs:   n.cursor,
		attrs:   attrs{},
	}
	return append([]span{root}, spans...)
}

// healthProbe is GET /healthz of the agent API, called by the uptime monitor.
func healthProbe(r *rng, at float64) span {
	ms := float64(r.intIn(40, 120))
	return span{
		service: probeService,
		traceID: r.hex(32),
		spanID:  r.hex(16),
		name:    "GET /healthz",
		kind:    kindClient,
		startMs: at,
		endMs:   at + ms,
		attrs:   httpCall("api.altamira.example", "GET", "/healthz", 200, "/healthz"),
	}
}

// portalRequest is a page of the orders portal: it asks the orders API for an order and reads the database.
func portalRequest(r *rng, at float64) []span {
	traceID := r.hex(32)
	rootID := r.hex(16)
	order := orderPool[r.intIn(0, len(orderPool)-1)]
	status := 200
	if r.next() < 0.1 {
		status = 404
	}
	ms := float64(r.intIn(60, 220))
	child := func(name string, a attrs, from, to float64) span {
		return span{
			service:      portalService,
			traceID:      traceID,
			spanID:       r.hex(16),
			parentSpanID: rootID,
			name:         name,
			kind:         kindClient,
			startMs:      at + from,
			endMs:        at + to,
			attrs:        a,
		}
	}
	root := span{
		service: portalService,
		traceID: traceID,
		spanID:  rootID,
		name:    "orders.page",
		kind:    kindInternal,
		startMs: at,
		endMs:   at + ms,
		attrs:   attrs{},
	}
	call := child("GET /api/orders",
		httpCall("orders-api.altamira.example", "GET", "/api/orders/"+order, status, "/api/orders/{id}"), 4, ms-30)
	query := child("SELECT orders", dbAttrs("SELECT", "orders"), ms-28, ms-4)
	return []span{root, call, query}
}

// dayTraffic is the probes and portal visits of one day.
func dayTraffic(r *rng, day, lastDay int) []span {
	var spans []span
	hours := []float64{0.5, 6.5, 12.5, 18.5}
	visits := 3
	if day == lastDay {
		hours = []float64{0.5, 4.5, 8.2}
		visits = 2
	}
	for _, hour := range hours {
		spans = append(spans, healthProbe(r, float64(day)*dayMs+hour*hourMs+float64(r.intIn(0, 60_000))))
	}
	for i := range visits {
		hour := float64(3 + i*2)
		if day != lastDay {
			hour = float64(r.intIn(8, 18))
		}
		spans = append(spans, portalRequest(r, float64(day)*dayMs+hour*hourMs+float64(r.intIn(0, 3_000_000)))...)
	}
	return spans
}

// trafficSpans returns all the traffic with no turn of the sample, for days 0 to lastDay.
func trafficSpans(r *rng, lastDay int) []span {
	var spans []span
	for day := 0; day <= lastDay; day++ {
		spans = append(spans, nightlySyncSpans(r, day)...)
		spans = append(spans, dayTraffic(r, day, lastDay)...)
	}
	return spans
}
