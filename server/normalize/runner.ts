/**
 * Normalizer runner (M06 T2, P6): reads the evidence ledger of one chain after the cursor, in
 * `seq` order, rebuilds the traces it touches with the adapters and writes the canonical
 * entities idempotently. Entities are a function of the ledger, so running it again over the
 * same chain changes nothing. One transaction per batch writes the entities and moves the cursor
 * together. The cursor row is locked `FOR UPDATE SKIP LOCKED`: a second normalizer of the same
 * chain (another replica, the hook and the sweep) returns at once instead of queueing; inside one
 * process `requestNormalize` marks the chain for a rerun, so an append is not lost.
 *
 * A batch that throws rolls back and leaves the cursor where it was, so no event is skipped; the
 * failure goes to the cursor row (`attempts`, `last_error`, `failed_at`, `retry_at`) and the chain
 * is retried with exponential backoff (10 s doubling up to 1 h). After `DEAD_LETTER_AFTER` failed
 * attempts the failing batch (cut to `DEAD_LETTER_BATCH` events, to keep the subtransactions of
 * one transaction few) is bisected inside one transaction (nested savepoints) down to the single
 * events that fail; those go to `normalize_skipped` (the poisoned seq, an error code, never the
 * payload) and the cursor moves past them, so one poisoned span cannot block a chain forever.
 * Only data errors (SQLSTATE 22, 23, 54: `isDataError`) are dead-lettered; any other error is
 * rethrown and handled by the backoff. Circuit breaker: if every event of a bisected batch
 * fails, the cause is not the events, so nothing is skipped and the error is rethrown.
 * `resetNormalization` clears the table, which retries them.
 */
import type { z } from "zod";
import { buildArtifactGraph } from "./artifacts";
import { pipelineIndexEvents } from "./pipeline";
import { and, asc, eq, gt, inArray, isNull, lte, sql } from "drizzle-orm";
import {
  endUserErasureTrace,
  evidenceEvent,
  normalizeCursor,
  normalizeSkipped,
} from "../db/schema";
import { latestStoredContent, type LedgerContext } from "../ledger";
import { describeError, isDataError } from "../utils/db-errors";
import { count, logEvent } from "../trace/metrics";
import { withTenant, type TenantTx } from "../utils/tenant";
import { ctxflowAdapter } from "./adapters/ctxflow";
import { openInferenceAdapter } from "./adapters/openinference";
import { otelClientAdapter } from "./adapters/otel-client";
import {
  MODEL_TRANSPORT_OPERATIONS,
  otelGenAiAdapter,
} from "./adapters/otel-genai";
import { dedup, type TraceEntities } from "./dedup";
import { parseGraphqlType } from "../../shared/operation-access";
import { prepareDrafts } from "../trace/keys";
import { clearDerived } from "./reset";
import { SpanIndex, type SpanInfo } from "./trace-index";
import { withStepParents } from "./step-scope";
import { AdapterRegistry } from "./registry";
import { writeEntities, type AggregateEntities } from "./store";
import { nanoToDate } from "../trace/values";
import {
  Attributes,
  MalformedObserverSpan,
  resourcePayloadSchema,
  scopePayloadSchema,
  spanEventSchema,
  type Adapter,
  type AdapterInput,
  type Entities,
  type ResourcePayload,
  type ScopePayload,
} from "../trace/types";

/**
 * Adapters of the running core: `ctxflow` (T3), `openinference` (T4), `otel-genai` (T5),
 * `otel-client` (6-2 T5: HTTP, database and MCP calls).
 */
export const defaultRegistry = new AdapterRegistry(
  [ctxflowAdapter, openInferenceAdapter, otelGenAiAdapter, otelClientAdapter],
  // Steps after the adapters whose output is part of the version tag: changing one replays every
  // chain once after the deploy. `ctxflow-core-tool-calls@1`: S3 (tools) counts a retrieval tool
  // with a name of its own as a tool call (`normalize/signals.ts`). `ctxflow-core-signals-s4@1`:
  // S4 (retrieval with ids) counts a `record` item like a scored item. `ctxflow-core-operations@3` (@2: review fixes of the nested twins and the unpaired MCP calls; @3: the HTTP session traffic of an MCP endpoint is transport):
  // `call_operation` rows (6-2 T6, T7). `ctxflow-core-tool-access@1`: `tool_call.access` from the
  // child calls (6-2 T9). `ctxflow-core-step-turns@1`: a turn per agent inside each step, with its
  // step, and `step`, `pipeline` and `artifact_edge` rows of generic steps (7-2b).
  [
    "ctxflow-core-tool-calls@1",
    "ctxflow-core-signals-s4@1",
    "ctxflow-core-operations@3",
    "ctxflow-core-tool-access@1",
    "ctxflow-core-step-turns@1",
  ],
);

export interface NormalizeOptions {
  /** Ledger events read per transaction. */
  batchSize?: number;
  registry?: AdapterRegistry;
  /** Run even if the chain is in backoff (manual retry after a fix). */
  ignoreBackoff?: boolean;
}

export interface NormalizeResult {
  /** Ledger events consumed (spans, resources and scopes). */
  events: number;
  /** Cursor after the run: last `seq` normalized. */
  cursor: number;
  /** True when the run stopped at its batch cap with ledger events left: call it again. */
  more: boolean;
}

const DEFAULT_BATCH = 500;
/**
 * Batches per `normalizeChain` call. Then it returns with `more` set and the caller requeues, so
 * a chain with a long backlog gives its slot back and the others get a turn.
 */
const MAX_BATCHES_PER_CALL = 20;
/** Consecutive failed attempts at one cursor position before the failing batch is bisected. */
const DEAD_LETTER_AFTER = 5;
/** Events per batch in dead-letter mode: bounds the savepoints (subtransactions) of one transaction. */
const DEAD_LETTER_BATCH = 50;
/** Hashes per `IN` list. */
const HASH_SLICE = 5000;
/** First retry delay after a failure; doubles per consecutive failure. */
const BACKOFF_BASE_SECONDS = 10;
const BACKOFF_MAX_SECONDS = 3600;
/** Adapter failures logged per batch; the rest is only counted. */
const ADAPTER_LOG_CAP = 20;

function chainWhere(chain: LedgerContext) {
  return and(
    eq(evidenceEvent.tenantId, chain.tenantId),
    eq(evidenceEvent.projectId, chain.projectId),
    eq(evidenceEvent.environmentId, chain.environmentId),
  );
}

/** Reads the resource and scope payloads that the span events reference (distinct hashes only). */
async function loadContent(
  tx: TenantTx,
  chain: LedgerContext,
  hashes: Iterable<string>,
): Promise<{
  resources: Map<string, ResourcePayload>;
  scopes: Map<string, ScopePayload>;
}> {
  const resources = new Map<string, ResourcePayload>();
  const scopes = new Map<string, ScopePayload>();
  const distinct = [...new Set(hashes)];
  for (let i = 0; i < distinct.length; i += HASH_SLICE) {
    const slice = distinct.slice(i, i + HASH_SLICE);
    const [rs, ss] = await Promise.all([
      latestStoredContent(tx, chain, "resource", slice),
      latestStoredContent(tx, chain, "scope", slice),
    ]);
    for (const row of rs) {
      const parsed = resourcePayloadSchema.safeParse(row.payload);
      if (parsed.success) resources.set(row.hash, parsed.data);
    }
    for (const row of ss) {
      const parsed = scopePayloadSchema.safeParse(row.payload);
      if (parsed.success) scopes.set(row.hash, parsed.data);
    }
  }
  return { resources, scopes };
}

/**
 * Span events of the traces up to `maxSeq`, in `seq` order, with only what adapters read: the
 * resource and scope hashes and the span without its `events` array (the bulk of a span).
 */
async function loadSpans(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
  maxSeq: number,
): Promise<{ seq: number; receivedAt: Date; payload: unknown }[]> {
  if (traceIds.length === 0) return [];
  return tx
    .select({
      seq: evidenceEvent.seq,
      receivedAt: evidenceEvent.receivedAt,
      payload: sql<unknown>`jsonb_build_object(
        'resource_hash', ${evidenceEvent.payload} -> 'resource_hash',
        'scope_hash', ${evidenceEvent.payload} -> 'scope_hash',
        'span', (${evidenceEvent.payload} -> 'span') - 'events')`,
    })
    .from(evidenceEvent)
    .where(
      and(
        chainWhere(chain),
        eq(evidenceEvent.kind, "span"),
        inArray(evidenceEvent.traceId, [...traceIds]),
        lte(evidenceEvent.seq, maxSeq),
        // Tombstones (end-user erasure, ADR-021) have no payload to read.
        isNull(evidenceEvent.redactedAt),
        // Traces of a pending end-user erasure stay hidden: nothing of them is derived.
        sql`not exists (select 1 from ${endUserErasureTrace}
          where ${endUserErasureTrace.tenantId} = ${evidenceEvent.tenantId}
            and ${endUserErasureTrace.projectId} = ${evidenceEvent.projectId}
            and ${endUserErasureTrace.environmentId} = ${evidenceEvent.environmentId}
            and ${endUserErasureTrace.traceId} = ${evidenceEvent.traceId})`,
        // Dead-lettered spans stay out of every rebuild.
        sql`not exists (select 1 from ${normalizeSkipped}
          where ${normalizeSkipped.tenantId} = ${evidenceEvent.tenantId}
            and ${normalizeSkipped.projectId} = ${evidenceEvent.projectId}
            and ${normalizeSkipped.environmentId} = ${evidenceEvent.environmentId}
            and ${normalizeSkipped.seq} = ${evidenceEvent.seq})`,
      ),
    )
    .orderBy(asc(evidenceEvent.seq));
}

interface BatchEvent {
  seq: number;
  kind: string;
  traceId: string | null;
}

/** What the adapters produced for the spans of a batch. */
interface Drafted {
  perTrace: Map<string, Entities[]>;
  /** What each span says about itself that `dedup` needs for operations, by `traceId/spanId`. */
  spanFacts: Map<string, Pick<SpanInfo, "dialect" | "graphqlType">>;
  aggregate: AggregateEntities;
  adapterFailures: number;
}

type SpanEventRow = z.infer<typeof spanEventSchema> & {
  seq: number;
  receivedAt: Date;
};

/** Counts level N2 observer events that carry no hash (accepted: the level promises one). */
function countMissingHashes(out: Entities): void {
  const missing =
    out.indexEvents.filter(
      (d) =>
        d.origin === "observer" && d.level === "N2" && d.textHash === undefined,
    ).length +
    out.sourceEvents.filter(
      (d) =>
        d.origin === "observer" &&
        d.level === "N2" &&
        d.sourceHash === undefined,
    ).length;
  if (missing > 0) count("observer_n2_without_hash", missing);
}

/** Counts and logs (up to the cap) one adapter failure on a new span. */
function reportAdapterFailure(
  adapter: Adapter,
  seq: number,
  error: unknown,
  drafted: Drafted,
): void {
  drafted.adapterFailures += 1;
  count(`adapter_failures.${adapter.name}@${adapter.version}`);
  if (drafted.adapterFailures > ADAPTER_LOG_CAP) return;
  logEvent(
    "warn",
    "normalize.adapter_failed",
    {
      adapter: adapter.name,
      version: adapter.version,
      seq,
      error: describeError(error),
      // Attribute key only, never a value.
      ...(error instanceof MalformedObserverSpan
        ? { reason: error.attribute }
        : {}),
    },
    error,
  );
}

/** OTLP `SpanKind` SERVER. */
const SPAN_KIND_SERVER = 2;

/**
 * `model` for a GenAI inference or embeddings span, `mcp` for the client side of an MCP call (its
 * HTTP calls are the transport), `other` for any other dialect span (the client call adapter does
 * not count).
 */
export function dialectOf(
  input: AdapterInput,
  selected: readonly Adapter[],
): "model" | "mcp" | "other" | undefined {
  if (!selected.some((a) => a.dialect !== "otel-client")) return undefined;
  const operation = input.spanAttributes.string("gen_ai.operation.name") ?? "";
  if (MODEL_TRANSPORT_OPERATIONS.has(operation)) return "model";
  const clientMcp =
    input.span.kind !== SPAN_KIND_SERVER &&
    input.spanAttributes.string("mcp.method.name") !== undefined;
  return clientMcp ? "mcp" : "other";
}

/** Dialect (client call adapter excluded) and GraphQL type of a span, for the operations of `dedup`. */
function recordSpanFacts(
  input: AdapterInput,
  selected: readonly Adapter[],
  drafted: Drafted,
): void {
  const graphqlType = parseGraphqlType(
    input.spanAttributes.string("graphql.operation.type"),
  );
  const dialect = dialectOf(input, selected);
  if (dialect === undefined && graphqlType === undefined) return;
  drafted.spanFacts.set(`${input.span.traceId}/${input.span.spanId}`, {
    ...(dialect === undefined ? {} : { dialect }),
    ...(graphqlType === undefined ? {} : { graphqlType }),
  });
}

/** Runs the adapters selected for one span and adds their drafts (new spans also feed the aggregates). */
function draftEvent(
  event: SpanEventRow,
  content: {
    resources: Map<string, ResourcePayload>;
    scopes: Map<string, ScopePayload>;
  },
  options: Required<NormalizeOptions>,
  after: number,
  drafted: Drafted,
): void {
  const isNew = event.seq > after;
  const resource = content.resources.get(event.resource_hash);
  const scope = content.scopes.get(event.scope_hash);
  if (resource === undefined || scope === undefined) {
    if (isNew) {
      logEvent("warn", "normalize.span_without_context", { seq: event.seq });
      count("span_without_context");
    }
    return;
  }
  const input: AdapterInput = {
    seq: event.seq,
    span: event.span,
    resource,
    scope,
    spanAttributes: new Attributes(event.span.attributes),
    resourceAttributes: new Attributes(resource.attributes),
    receivedAt: event.receivedAt,
  };
  const drafts = drafted.perTrace.get(event.span.traceId) ?? [];
  drafted.perTrace.set(event.span.traceId, drafts);
  const selected = options.registry.select(input);
  recordSpanFacts(input, selected, drafted);
  for (const adapter of selected) {
    try {
      const out = prepareDrafts(
        adapter.normalize(input),
        event.seq,
        event.span,
      );
      drafts.push(out);
      if (isNew) {
        countMissingHashes(out);
        drafted.aggregate.agents.push(...out.agents);
        drafted.aggregate.principals.push(...out.principals);
        drafted.aggregate.conversations.push(...out.conversations);
        drafted.aggregate.signals.push(...out.signals);
        drafted.aggregate.indexEvents.push(...out.indexEvents);
        drafted.aggregate.sourceEvents.push(...out.sourceEvents);
      }
    } catch (error) {
      // A failing adapter must not stop the chain; the span is skipped until the adapter is
      // fixed and the chain reset (derived data is recomputable). It is reported once, when the
      // span is new.
      if (!isNew) continue;
      reportAdapterFailure(adapter, event.seq, error, drafted);
    }
  }
}

/**
 * Normalizes the events of `batch` (consecutive after `after`) in the open transaction: rebuilds
 * the traces they touch, writes the entities. Does not move the cursor.
 */
async function processEvents(
  tx: TenantTx,
  chain: LedgerContext,
  options: Required<NormalizeOptions>,
  after: number,
  batch: readonly BatchEvent[],
): Promise<void> {
  const last = batch.at(-1);
  if (last === undefined) return;
  // Traces touched by the batch are rebuilt from ALL their spans up to the end of the batch,
  // so a trace that straddles two batches gives the same result as one that does not.
  const traceIds = [
    ...new Set(
      batch.flatMap((e) =>
        e.kind === "span" && e.traceId !== null ? [e.traceId] : [],
      ),
    ),
  ];
  const spanRows = await loadSpans(tx, chain, traceIds, last.seq);
  const events = spanRows.flatMap((row) => {
    const parsed = spanEventSchema.safeParse(row.payload);
    if (parsed.success) {
      return [{ seq: row.seq, receivedAt: row.receivedAt, ...parsed.data }];
    }
    if (row.seq > after) {
      logEvent("warn", "normalize.span_unreadable", { seq: row.seq });
      count("span_unreadable");
    }
    return [];
  });
  const content = await loadContent(
    tx,
    chain,
    events.flatMap((e) => [e.resource_hash, e.scope_hash]),
  );

  const drafted: Drafted = {
    perTrace: new Map(),
    spanFacts: new Map(),
    // Aggregates come from the spans that are new in this batch only (see `aggregate.ts`).
    aggregate: {
      agents: [],
      principals: [],
      conversations: [],
      signals: [],
      indexEvents: [],
      sourceEvents: [],
    },
    adapterFailures: 0,
  };
  for (const event of events)
    draftEvent(event, content, options, after, drafted);
  if (drafted.adapterFailures > ADAPTER_LOG_CAP) {
    logEvent("warn", "normalize.adapter_failed_more", {
      failures: drafted.adapterFailures,
      logged: ADAPTER_LOG_CAP,
    });
  }

  const spansByTrace = new Map<string, SpanInfo[]>();
  for (const { span } of events) {
    const list = spansByTrace.get(span.traceId) ?? [];
    list.push({
      spanId: span.spanId,
      parentSpanId: span.parentSpanId,
      startedAt: nanoToDate(span.startTimeUnixNano),
      endedAt: nanoToDate(span.endTimeUnixNano),
      kind: span.kind,
      startNs: BigInt(span.startTimeUnixNano),
      endNs: BigInt(span.endTimeUnixNano),
      ...drafted.spanFacts.get(`${span.traceId}/${span.spanId}`),
    });
    spansByTrace.set(span.traceId, list);
  }
  const trace: TraceEntities = {
    turns: [],
    toolCalls: [],
    contextItems: [],
    operations: [],
    recordWrites: [],
  };
  for (const drafts of drafted.perTrace.values()) {
    drafted.aggregate.indexEvents.push(
      ...pipelineIndexEvents(
        drafts.flatMap((d) => d.pipelineSpans),
        after,
      ),
    );
  }
  for (const [traceId, drafts] of drafted.perTrace) {
    const merged = dedup(drafts, spansByTrace.get(traceId) ?? []);
    trace.turns.push(...merged.turns);
    trace.toolCalls.push(...merged.toolCalls);
    trace.contextItems.push(...merged.contextItems);
    trace.operations.push(...merged.operations);
    trace.recordWrites.push(...merged.recordWrites);
  }
  const { aggregate } = drafted;
  // Steps of every touched trace, in `seq` order of their spans, with the step above each one: the graph is a function of them.
  const graph = buildArtifactGraph(
    [...drafted.perTrace].flatMap(([traceId, drafts]) =>
      withStepParents(
        drafts.flatMap((d) => d.steps),
        new SpanIndex(spansByTrace.get(traceId) ?? []),
      ),
    ),
  );
  await writeEntities(tx, chain, traceIds, trace, aggregate, graph);
}

/**
 * Dead-letter pass: tries `batch` in a savepoint; when it fails, splits it in two and tries each
 * half (the right half starts after the last event of the left one, as a real batch would), down
 * to single events. A single span event that still fails with a data error goes to
 * `normalize_skipped`. Any other error (see `isDataError`) is rethrown, the chain keeps its
 * backoff and the events are not lost. Returns the number of events skipped, with the first
 * error they raised.
 */
async function isolate(
  tx: TenantTx,
  chain: LedgerContext,
  options: Required<NormalizeOptions>,
  after: number,
  batch: readonly BatchEvent[],
): Promise<{ skipped: number; error: unknown }> {
  try {
    await tx.transaction((inner) =>
      processEvents(inner, chain, options, after, batch),
    );
    return { skipped: 0, error: undefined };
  } catch (error) {
    if (!isDataError(error)) throw error;
    const only = batch.length === 1 ? batch[0] : undefined;
    if (only !== undefined) {
      if (only.kind !== "span") throw error;
      const code = describeError(error).slice(0, 200);
      await tx
        .insert(normalizeSkipped)
        .values({
          tenantId: chain.tenantId,
          projectId: chain.projectId,
          environmentId: chain.environmentId,
          seq: only.seq,
          errorCode: code,
          adapterVersion: options.registry.versionTag(),
        })
        .onConflictDoNothing();
      count("events_skipped");
      logEvent("error", "normalize.event_skipped", {
        tenantId: chain.tenantId,
        projectId: chain.projectId,
        environmentId: chain.environmentId,
        seq: only.seq,
        error: code,
      });
      return { skipped: 1, error };
    }
    const mid = batch.length >> 1;
    const left = batch.slice(0, mid);
    const a = await isolate(tx, chain, options, after, left);
    const b = await isolate(
      tx,
      chain,
      options,
      left.at(-1)?.seq ?? after,
      batch.slice(mid),
    );
    return { skipped: a.skipped + b.skipped, error: a.error ?? b.error };
  }
}

/** Locks the chain's cursor row (`FOR UPDATE SKIP LOCKED`); undefined when another run holds it. */
async function lockCursor(tx: TenantTx, chain: LedgerContext) {
  const [row] = await tx
    .select({
      lastSeq: normalizeCursor.lastSeq,
      adapterTag: normalizeCursor.adapterTag,
      attempts: normalizeCursor.attempts,
      backedOff: sql<boolean>`coalesce(${normalizeCursor.retryAt} > now(), false)`,
    })
    .from(normalizeCursor)
    .where(
      and(
        eq(normalizeCursor.tenantId, chain.tenantId),
        eq(normalizeCursor.projectId, chain.projectId),
        eq(normalizeCursor.environmentId, chain.environmentId),
      ),
    )
    .for("update", { skipLocked: true });
  return row;
}

/**
 * Adapter versions changed since the chain was normalized (`normalize_cursor.adapter_tag`): its
 * rows are stale, so clear them, zero the cursor and store the new tag, in a transaction of its
 * own that commits before the first replay batch. A replay batch that then fails rolls back only
 * itself: the failure counts on the cursor (`attempts`, kept across the reset, backoff, dead
 * letter) like any other, and the reset is not repeated, so a poisoned event cannot block the chain after an upgrade.
 */
async function resetIfStale(
  chain: LedgerContext,
  options: Required<NormalizeOptions>,
): Promise<void> {
  const tag = options.registry.versionTag();
  await withTenant(
    chain,
    async (tx) => {
      const stored = await lockCursor(tx, chain);
      if (stored === undefined) return;
      if (stored.backedOff && !options.ignoreBackoff) return;
      if (stored.adapterTag === tag || stored.lastSeq === 0) return;
      await clearDerived(tx, chain);
      await tx
        .update(normalizeCursor)
        .set({ adapterTag: tag, attempts: stored.attempts })
        .where(
          and(
            eq(normalizeCursor.tenantId, chain.tenantId),
            eq(normalizeCursor.projectId, chain.projectId),
            eq(normalizeCursor.environmentId, chain.environmentId),
          ),
        );
      count("adapter_replays");
      logEvent("info", "normalize.adapter_replay", {
        tenantId: chain.tenantId,
        projectId: chain.projectId,
        environmentId: chain.environmentId,
        from: stored.adapterTag,
        to: tag,
      });
    },
    { projectId: chain.projectId },
  );
}

/** One batch in one transaction. Returns null when there is nothing after the cursor. */
async function normalizeBatch(
  chain: LedgerContext,
  options: Required<NormalizeOptions>,
): Promise<NormalizeResult | null> {
  await resetIfStale(chain, options);
  const tag = options.registry.versionTag();
  return withTenant(
    chain,
    async (tx) => {
      await tx
        .insert(normalizeCursor)
        .values({
          tenantId: chain.tenantId,
          projectId: chain.projectId,
          environmentId: chain.environmentId,
        })
        .onConflictDoNothing();
      const stored = await lockCursor(tx, chain);
      // No row: another normalizer holds the lock. It may have read the head already, so the caller
      // that has new events asks for a rerun (`requestNormalize`); across processes the sweep does.
      if (stored === undefined) return null;
      if (stored.backedOff && !options.ignoreBackoff) return null;
      const cursor = stored;
      const limit =
        cursor.attempts >= DEAD_LETTER_AFTER
          ? Math.min(options.batchSize, DEAD_LETTER_BATCH)
          : options.batchSize;
      const batch = await tx
        .select({
          seq: evidenceEvent.seq,
          kind: evidenceEvent.kind,
          traceId: evidenceEvent.traceId,
        })
        .from(evidenceEvent)
        .where(and(chainWhere(chain), gt(evidenceEvent.seq, cursor.lastSeq)))
        .orderBy(asc(evidenceEvent.seq))
        .limit(limit);
      const last = batch.at(-1);
      if (last === undefined) return null;

      // Stays in dead-letter mode after a batch that skipped events and was full: poison tends
      // to come in runs, and a normal batch would fail again and wait out a backoff.
      let nextAttempts = 0;
      if (cursor.attempts >= DEAD_LETTER_AFTER) {
        const { skipped, error } = await isolate(
          tx,
          chain,
          options,
          cursor.lastSeq,
          batch,
        );
        // Circuit breaker: every event failing says the cause is not the events. Rethrowing rolls
        // the transaction back, so none of the skips is kept.
        if (batch.length > 1 && skipped === batch.length) throw error;
        if (skipped > 0 && batch.length === limit) {
          nextAttempts = DEAD_LETTER_AFTER;
        }
      } else {
        await processEvents(tx, chain, options, cursor.lastSeq, batch);
      }

      await tx
        .update(normalizeCursor)
        .set({
          lastSeq: last.seq,
          adapterTag: tag,
          updatedAt: new Date(),
          attempts: nextAttempts,
          lastError: null,
          failedAt: null,
          retryAt: null,
        })
        .where(
          and(
            eq(normalizeCursor.tenantId, chain.tenantId),
            eq(normalizeCursor.projectId, chain.projectId),
            eq(normalizeCursor.environmentId, chain.environmentId),
          ),
        );
      return { events: batch.length, cursor: last.seq, more: false };
    },
    { projectId: chain.projectId },
  );
}

/**
 * Stores a failed run on the cursor row (a separate transaction: the batch one rolled back):
 * error name and code only, one more attempt, and the time of the next try. The cursor does not
 * move, so the same events are read again after the backoff.
 */
async function recordFailure(
  chain: LedgerContext,
  error: unknown,
): Promise<void> {
  const name = describeError(error).slice(0, 200);
  try {
    const [row] = await withTenant(
      chain,
      (tx) =>
        tx
          .insert(normalizeCursor)
          .values({
            tenantId: chain.tenantId,
            projectId: chain.projectId,
            environmentId: chain.environmentId,
            attempts: 1,
            lastError: name,
            failedAt: sql`now()`,
            retryAt: sql`now() + make_interval(secs => ${sql.raw(String(BACKOFF_BASE_SECONDS))})`,
          })
          .onConflictDoUpdate({
            target: [
              normalizeCursor.tenantId,
              normalizeCursor.projectId,
              normalizeCursor.environmentId,
            ],
            set: {
              attempts: sql`${normalizeCursor.attempts} + 1`,
              lastError: name,
              failedAt: sql`now()`,
              retryAt: sql`now() + make_interval(secs => least(${sql.raw(String(BACKOFF_BASE_SECONDS))} * power(2, ${normalizeCursor.attempts}), ${sql.raw(String(BACKOFF_MAX_SECONDS))}))`,
            },
          })
          .returning({ attempts: normalizeCursor.attempts }),
      { projectId: chain.projectId },
    );
    count("chain_failures");
    logEvent(
      "error",
      "normalize.chain_failed",
      {
        tenantId: chain.tenantId,
        projectId: chain.projectId,
        environmentId: chain.environmentId,
        error: name,
        attempts: row?.attempts ?? null,
      },
      error,
    );
  } catch (inner) {
    logEvent("error", "normalize.record_failure_failed", {
      tenantId: chain.tenantId,
      projectId: chain.projectId,
      environmentId: chain.environmentId,
      error: describeError(inner),
    });
  }
}

/**
 * Normalizes the ledger events of the chain after its cursor, batch by batch, at most
 * `MAX_BATCHES_PER_CALL` batches (`more` tells the caller to requeue it). Safe to call
 * concurrently and repeatedly: a second call over the same chain changes no row, and one that
 * finds the chain locked or in backoff returns without doing anything. A failing batch is
 * recorded on the cursor (see `recordFailure`) and the error is rethrown.
 */
export async function normalizeChain(
  chain: LedgerContext,
  options: NormalizeOptions = {},
): Promise<NormalizeResult> {
  const resolved: Required<NormalizeOptions> = {
    batchSize: options.batchSize ?? DEFAULT_BATCH,
    registry: options.registry ?? defaultRegistry,
    ignoreBackoff: options.ignoreBackoff ?? false,
  };
  let events = 0;
  let cursor = 0;
  let more = false;
  try {
    for (let i = 0; ; i++) {
      if (i === MAX_BATCHES_PER_CALL) {
        more = true;
        break;
      }
      const result = await normalizeBatch(chain, resolved);
      if (result === null) break;
      events += result.events;
      cursor = result.cursor;
    }
  } catch (error) {
    await recordFailure(chain, error);
    throw error;
  }
  if (cursor === 0) cursor = await currentCursor(chain);
  return { events, cursor, more };
}

async function currentCursor(chain: LedgerContext): Promise<number> {
  return withTenant(
    chain,
    async (tx) => {
      const [row] = await tx
        .select({ lastSeq: normalizeCursor.lastSeq })
        .from(normalizeCursor)
        .where(
          and(
            eq(normalizeCursor.tenantId, chain.tenantId),
            eq(normalizeCursor.projectId, chain.projectId),
            eq(normalizeCursor.environmentId, chain.environmentId),
          ),
        );
      return row?.lastSeq ?? 0;
    },
    { projectId: chain.projectId },
  );
}
