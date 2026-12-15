/**
 * Sample data of the demo agent: a week of traces of a fictional support assistant (`trix`,
 * built by `scripts/demo-sample/build.ts`), loaded into an environment so that every view of it has
 * data. The fixture goes through the same path as a request to `/v1/traces`: decode, `toLedgerBatch`
 * and `appendSpans` with the text and projection hooks, under the same hard cap. Only the ids
 * (new for every load) and the times (moved to end just before `now`) differ from the fixture.
 */
import { promisify } from "node:util";
import { gunzip } from "node:zlib";
import { useStorage } from "nitropack/runtime";
import { limitExceeded } from "../errors";
import { decodeTraceRequest, toLedgerBatch } from "../ingest";
import { appendSpans, composeAppendHooks, type LedgerContext } from "../ledger";
import { hardCap, monthSpans } from "../limits";
import { textHook } from "../text/text.service";
import { projectionHook } from "../trace/trace.repo";

const gunzipAsync = promisify(gunzip);

type TraceRequest = ReturnType<typeof decodeTraceRequest>;
type ResourceSpans = TraceRequest["resourceSpans"][number];
type Span = ResourceSpans["scopeSpans"][number]["spans"][number];

/** Name of the bundled fixture (see `serverAssets` in `nitro.config.ts`). */
const FIXTURE = "demo.otlp.json.gz";
/** Spans of one append: a hundred-odd traces, far under what the route accepts. */
const BATCH_SPANS = 400;
const DAY_NS = 86_400_000_000_000n;
/** The data ends this long before the load, so no span is in the future. */
const MARGIN_NS = 60_000_000_000n;

/** The fixture as bundled: an asset (a `Uint8Array` in the built server), so it also works on Workers. */
async function readFixture(): Promise<Uint8Array> {
  const bytes: unknown =
    await useStorage("assets:demo-sample").getItemRaw(FIXTURE);
  if (!(bytes instanceof Uint8Array)) {
    throw new Error(`demo sample: asset ${FIXTURE} is missing`);
  }
  return gunzipAsync(bytes);
}

/** Random lowercase hex of `bytes` bytes. */
function randomHex(bytes: number): string {
  const data = new Uint8Array(bytes);
  crypto.getRandomValues(data);
  return Array.from(data, (b) => b.toString(16).padStart(2, "0")).join("");
}

/** Latest end time of the fixture, in ns. */
function lastEnd(request: TraceRequest): bigint {
  let last = 0n;
  for (const resource of request.resourceSpans)
    for (const scope of resource.scopeSpans)
      for (const span of scope.spans) {
        const end = BigInt(span.endTimeUnixNano);
        if (end > last) last = end;
      }
  return last;
}

/**
 * The fixture with new trace and span ids (the same new id wherever an old one appears, so the
 * parent links hold) and its times moved by a whole number of days, so that the last span ends
 * before `now` and the days of the fixture stay UTC days.
 */
export function remapSample(request: TraceRequest, now: Date): TraceRequest {
  const nowNs = BigInt(now.getTime()) * 1_000_000n;
  const shift = ((nowNs - MARGIN_NS - lastEnd(request)) / DAY_NS) * DAY_NS;
  const traces = new Map<string, string>();
  const spans = new Map<string, string>();
  const traceOf = (id: string): string => {
    const known = traces.get(id) ?? randomHex(16);
    traces.set(id, known);
    return known;
  };
  const spanOf = (trace: string, id: string): string => {
    if (id === "") return "";
    const known = spans.get(`${trace}/${id}`) ?? randomHex(8);
    spans.set(`${trace}/${id}`, known);
    return known;
  };
  const moved = (ns: string): string => String(BigInt(ns) + shift);
  const mapSpan = (span: Span): Span => ({
    ...span,
    traceId: traceOf(span.traceId),
    spanId: spanOf(span.traceId, span.spanId),
    parentSpanId: spanOf(span.traceId, span.parentSpanId),
    startTimeUnixNano: moved(span.startTimeUnixNano),
    endTimeUnixNano: moved(span.endTimeUnixNano),
    events: span.events.map((e) => ({
      ...e,
      timeUnixNano: moved(e.timeUnixNano),
    })),
  });
  return {
    resourceSpans: request.resourceSpans.map((resource) => ({
      ...resource,
      scopeSpans: resource.scopeSpans.map((scope) => ({
        ...scope,
        spans: scope.spans.map(mapSpan),
      })),
    })),
  };
}

/** The request cut into requests of at most `size` spans each, with the resources and scopes they need. */
export function splitRequest(
  request: TraceRequest,
  size: number,
): TraceRequest[] {
  const batches: TraceRequest[] = [];
  for (const resource of request.resourceSpans) {
    for (const scope of resource.scopeSpans) {
      for (let at = 0; at < scope.spans.length; at += size) {
        batches.push({
          resourceSpans: [
            {
              ...resource,
              scopeSpans: [
                { ...scope, spans: scope.spans.slice(at, at + size) },
              ],
            },
          ],
        });
      }
    }
  }
  return batches;
}

/**
 * Loads the sample data into the environment of `chain`: the spans of the last week, ending just
 * before `now`. Appends in several batches; refuses (before a batch) when the organization is at its
 * hard cap of spans, like the ingest route does.
 *
 * @public Called when the demo project is created.
 */
export async function loadSampleData(
  chain: LedgerContext,
  now: Date,
): Promise<{ spans: number }> {
  const sample = remapSample(
    decodeTraceRequest(await readFixture(), "json"),
    now,
  );
  const cap = await hardCap(chain.tenantId);
  let spans = 0;
  for (const request of splitRequest(sample, BATCH_SPANS)) {
    if (cap !== null && (await monthSpans(chain.tenantId, now)) >= cap) {
      throw limitExceeded({ limit: "spans.per_month", max: cap });
    }
    const ingest = toLedgerBatch(request, { storeText: true });
    await appendSpans(
      chain,
      ingest.batch,
      composeAppendHooks(textHook(chain, ingest), projectionHook(chain)),
    );
    spans += ingest.batch.spans.length;
  }
  return { spans };
}
