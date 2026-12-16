/**
 * Traffic that belongs to no turn and no pipeline run: the nightly synchronisation of the orders
 * table (HTTP and database calls, and the write of the records the agent later reads) and
 * the requests of two services that answer the web (a health probe and the orders portal).
 */
import { dbAttrs } from "./conversations.ts";
import { KIND, type Attrs, type Rng, type SampleSpan } from "./otlp.ts";
import { ORDER_POOL } from "./topics.ts";

const DAY = 86_400_000;
const HOUR = 3_600_000;
const JOB_SERVICE = "orders-sync-job";

/** An HTTP client call to a company service. */
function httpCall(
  host: string,
  method: string,
  target: string,
  status: number,
  template?: string,
): Attrs {
  return {
    "ctxflow.call.protocol": "http",
    "ctxflow.call.operation": method,
    "ctxflow.call.scheme": "https",
    "ctxflow.call.host": host,
    "ctxflow.call.port": 443,
    "ctxflow.call.target": target,
    "ctxflow.call.target_template": template,
    "ctxflow.call.status_code": status,
    "ctxflow.call.status": status >= 500 ? "error" : "ok",
  };
}

/** The nightly synchronisation at 02:00 of `day`: one trace, no turn. */
function nightlySync(rng: Rng, day: number): SampleSpan[] {
  const traceId = rng.hex(32);
  const rootId = rng.hex(16);
  const start = day * DAY + 2 * HOUR;
  let cursor = start + 20;
  const child = (
    name: string,
    attrs: Attrs,
    ms: number,
    failed = false,
  ): SampleSpan => {
    const span: SampleSpan = {
      service: JOB_SERVICE,
      traceId,
      spanId: rng.hex(16),
      parentSpanId: rootId,
      name,
      kind:
        attrs["ctxflow.call.protocol"] === undefined
          ? KIND.internal
          : KIND.client,
      startMs: cursor,
      endMs: cursor + ms,
      attrs,
      ...(failed ? { error: "notification endpoint answered 500" } : {}),
    };
    cursor += ms + 15;
    return span;
  };
  const spans: SampleSpan[] = [
    child(
      "GET /api/v2/orders",
      httpCall(
        "erp.altamira.example",
        "GET",
        "/api/v2/orders",
        200,
        "/api/v2/orders",
      ),
      rng.int(900, 1700),
    ),
  ];
  for (let i = 0; i < 3; i++) {
    const carrier = `CAR-0${rng.int(1, 9)}`;
    spans.push(
      child(
        "GET /api/v2/carriers",
        httpCall(
          "erp.altamira.example",
          "GET",
          `/api/v2/carriers/${carrier}`,
          200,
          "/api/v2/carriers/{id}",
        ),
        rng.int(120, 380),
      ),
    );
  }
  spans.push(
    child("SELECT orders", dbAttrs("SELECT", "orders"), rng.int(30, 90)),
    child(
      "INSERT orders_snapshot",
      dbAttrs("INSERT", "orders_snapshot"),
      rng.int(180, 420),
    ),
  );
  spans.push({
    ...child(
      "data.write client.orders",
      {
        "ctxflow.data.operation": "write",
        "ctxflow.data.kind": "sql",
        "ctxflow.data.source": "client.orders",
        "ctxflow.data.record_ids": ORDER_POOL,
        "ctxflow.data.record_versions": ORDER_POOL.map(() => `rev-${day}`),
        "ctxflow.data.row_count": ORDER_POOL.length,
      },
      rng.int(200, 520),
    ),
  });
  // One night the notification endpoint fails; the job carries on.
  spans.push(
    child(
      "POST /hooks/orders-synced",
      httpCall(
        "hooks.altamira.example",
        "POST",
        "/hooks/orders-synced",
        day === 3 ? 500 : 204,
      ),
      rng.int(60, 140),
      day === 3,
    ),
  );
  const end = cursor;
  return [
    {
      service: JOB_SERVICE,
      traceId,
      spanId: rootId,
      name: "orders.sync",
      kind: KIND.internal,
      startMs: start,
      endMs: end,
      attrs: {},
    },
    ...spans,
  ];
}

/** `GET /healthz` of the agent API, called by the uptime monitor. */
function healthProbe(rng: Rng, at: number): SampleSpan {
  const ms = rng.int(40, 120);
  return {
    service: "uptime-probe",
    traceId: rng.hex(32),
    spanId: rng.hex(16),
    name: "GET /healthz",
    kind: KIND.client,
    startMs: at,
    endMs: at + ms,
    attrs: httpCall("api.altamira.example", "GET", "/healthz", 200, "/healthz"),
  };
}

/** A page of the orders portal: it asks the orders API for an order and reads the database. */
function portalRequest(rng: Rng, at: number): SampleSpan[] {
  const traceId = rng.hex(32);
  const rootId = rng.hex(16);
  const order = rng.pick(ORDER_POOL);
  const missing = rng.next() < 0.1;
  const ms = rng.int(60, 220);
  const child = (name: string, attrs: Attrs, from: number, to: number) => ({
    service: "orders-portal",
    traceId,
    spanId: rng.hex(16),
    parentSpanId: rootId,
    name,
    kind: KIND.client,
    startMs: at + from,
    endMs: at + to,
    attrs,
  });
  return [
    {
      service: "orders-portal",
      traceId,
      spanId: rootId,
      name: "orders.page",
      kind: KIND.internal,
      startMs: at,
      endMs: at + ms,
      attrs: {},
    },
    child(
      "GET /api/orders",
      httpCall(
        "orders-api.altamira.example",
        "GET",
        `/api/orders/${order}`,
        missing ? 404 : 200,
        "/api/orders/{id}",
      ),
      4,
      ms - 30,
    ),
    child("SELECT orders", dbAttrs("SELECT", "orders"), ms - 28, ms - 4),
  ];
}

/** All the traffic with no turn of the sample, for days 0 to `lastDay`. */
export function trafficSpans(rng: Rng, lastDay: number): SampleSpan[] {
  const spans: SampleSpan[] = [];
  for (let day = 0; day <= lastDay; day++) {
    spans.push(...nightlySync(rng, day));
    const hours = day === lastDay ? [0.5, 4.5, 8.2] : [0.5, 6.5, 12.5, 18.5];
    for (const hour of hours) {
      spans.push(
        healthProbe(rng, day * DAY + hour * HOUR + rng.int(0, 60_000)),
      );
    }
    const visits = day === lastDay ? 2 : 3;
    for (let i = 0; i < visits; i++) {
      const hour = day === lastDay ? 3 + i * 2 : rng.int(8, 18);
      spans.push(
        ...portalRequest(rng, day * DAY + hour * HOUR + rng.int(0, 3_000_000)),
      );
    }
  }
  return spans;
}
