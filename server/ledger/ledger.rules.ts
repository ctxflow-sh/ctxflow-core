/**
 * Pure rules of the evidence ledger: how a batch is serialized, deduplicated and hashed before it
 * gets a `seq`, how the chain rows are built from the head, and how a stored row is verified. No
 * I/O: `ledger.repo.ts` reads and writes, `ledger.service.ts` orchestrates.
 */
import { z } from "zod";
import { endUserKeys } from "../semconv/dialects";
import {
  canonicalJson,
  chainHash,
  envelopeCanonical,
  jsonValueSchema,
  sha256Hex,
  type JsonValue,
} from "./canonical";

export { type JsonValue } from "./canonical";

/** Chain identity: where evidence is appended and read. */
export interface LedgerContext {
  tenantId: string;
  projectId: string;
  environmentId: string;
  /**
   * Read floor: an ISO instant, set by `withEnvironment` when the environment has a ledger retention.
   * A read shows only rows received on or after it. Absent on write paths and with no retention.
   */
  floor?: string;
}

/** One span; `resource` and `scope` index into the batch lists. `span` holds its ids and times. */
interface LedgerSpan {
  resource: number;
  scope: number;
  span: JsonValue;
}

/** What one request appends: distinct resources and scopes, and the spans that reference them. */
export interface LedgerBatch {
  resources: readonly JsonValue[];
  scopes: readonly JsonValue[];
  spans: readonly LedgerSpan[];
}

/**
 * Result of `verifyChain`: the chain length and head hash, or the first row that fails.
 *
 * @public Return type of the ledger verifier API.
 */
export type ChainVerification =
  | {
      ok: true;
      length: number;
      headHash: string | null;
      /** `seq` of the floor a retention cut stored; null for a chain never cut. */
      floor: number | null;
    }
  | { ok: false; seq: number; reason: string };

/** The batch is too big to append (canonical size above {@link MAX_BATCH_CANONICAL_BYTES}). */
export class LedgerLimitError extends Error {}

/** Cap on the canonical JSON of one append, so one request cannot hold the chain lock for long. */
const MAX_BATCH_CANONICAL_BYTES = 16 * 1024 * 1024;

type EventKind = "span" | "resource" | "scope";

/** Rows per INSERT statement (14 columns each, far below the 65534 parameter limit). */
export const INSERT_BATCH = 500;
/** Rows per read page of `verifyChain`. */
export const READ_PAGE = 1000;

/** Start of the UTC day of `at`. */
export function utcDayStart(at: Date): Date {
  return new Date(
    Date.UTC(at.getUTCFullYear(), at.getUTCMonth(), at.getUTCDate()),
  );
}

/**
 * Payload of a tombstone (end-user erasure): what the database writes in place of the
 * payload of a span row (`ctxflow_erasure_step`, migration 0079). Never a hash input again: the
 * row is verified by its stored `hash`.
 */
export const TOMBSTONE_PAYLOAD = { redacted: true } as const;

const spanAttributesSchema = z.object({
  span: z.object({
    attributes: z
      .array(z.object({ key: z.string(), value: z.unknown() }))
      .optional(),
  }),
});
const stringValueSchema = z.object({ stringValue: z.string() });

/**
 * Attributes that name an end user: the lookup of `end_user_trace` is made from them. The same set
 * the projection reads (`ctxflow.end_user.id` and every compat source of it), so search and erase
 * find exactly the users the readers show. `ctxflow_trace_names_user` (SQL) lists the same keys.
 */
const END_USER_KEYS: ReadonlySet<string> = endUserKeys();
const END_USER_KEY_LIST: readonly string[] = [...END_USER_KEYS];
/** Longest user id the lookup keeps (the erasure search takes ids up to the same size). */
const MAX_END_USER_BYTES = 1024;

/** A row of `end_user_trace`: a user named in a trace, with the first `seq` that names it. */
export interface EndUserTraceRow extends LedgerContext {
  userRef: string;
  traceId: string;
  firstSeq: number;
}

/**
 * Lookup rows of the spans of a batch: one per (user id, trace), with the first `seq` of the batch
 * that names the user in the trace. Reads only the `END_USER_KEYS` span attributes
 * (string values); an empty batch result costs nothing. `firstSeq` is the `seq` of `spans[0]`.
 */
export function endUserRows(
  ctx: LedgerContext,
  spans: readonly PreparedEvent[],
  firstSeq: number,
): EndUserTraceRow[] {
  const rows = new Map<string, EndUserTraceRow>();
  spans.forEach((event, i) => {
    // Cheap test on the canonical text first: most spans name no user.
    if (
      event.traceId === null ||
      !END_USER_KEY_LIST.some((key) => event.canonical.includes(`"${key}"`))
    ) {
      return;
    }
    const parsed = spanAttributesSchema.safeParse(event.payload);
    if (!parsed.success) return;
    for (const attribute of parsed.data.span.attributes ?? []) {
      if (!END_USER_KEYS.has(attribute.key)) continue;
      const value = stringValueSchema.safeParse(attribute.value);
      if (!value.success) continue;
      const userRef = value.data.stringValue;
      if (userRef === "" || Buffer.byteLength(userRef) > MAX_END_USER_BYTES) {
        continue;
      }
      const key = `${userRef}\0${event.traceId}`;
      if (!rows.has(key)) {
        rows.set(key, {
          ...ctx,
          userRef,
          traceId: event.traceId,
          firstSeq: firstSeq + i,
        });
      }
    }
  });
  return [...rows.values()];
}

/** A payload serialized and hashed, ready to get a seq. Built before any lock is taken. */
export interface PreparedEvent {
  kind: EventKind;
  payload: JsonValue;
  canonical: string;
  contentHash: string;
  traceId: string | null;
  spanId: string | null;
  eventTime: Date | null;
}

const spanPayloadSchema = z.object({
  resource_hash: z.string(),
  scope_hash: z.string(),
  span: z.object({
    traceId: z.string(),
    spanId: z.string(),
    startTimeUnixNano: z.string().regex(/^\d+$/),
  }),
});

/** Columns of an event that are derived from its payload (and so must match it). */
function indexColumns(
  kind: EventKind,
  payload: JsonValue,
): Pick<PreparedEvent, "traceId" | "spanId" | "eventTime"> | null {
  if (kind !== "span") return { traceId: null, spanId: null, eventTime: null };
  const parsed = spanPayloadSchema.safeParse(payload);
  if (!parsed.success) return null;
  const { traceId, spanId, startTimeUnixNano } = parsed.data.span;
  const ms = Number(BigInt(startTimeUnixNano) / BigInt(1_000_000));
  return { traceId, spanId, eventTime: ms > 0 ? new Date(ms) : null };
}

function prepareEvent(kind: EventKind, payload: JsonValue): PreparedEvent {
  const canonical = canonicalJson(payload);
  const columns = indexColumns(kind, payload);
  if (columns === null) throw new Error("ledger: span payload has no ids");
  return {
    kind,
    payload,
    canonical,
    contentHash: sha256Hex(canonical),
    ...columns,
  };
}

/** Prepares each payload and keeps one event per distinct `contentHash`; returns the old-to-new index map. */
function dedupe(
  kind: EventKind,
  payloads: readonly JsonValue[],
): { events: PreparedEvent[]; remap: number[] } {
  const events: PreparedEvent[] = [];
  const byHash = new Map<string, number>();
  const remap = payloads.map((payload) => {
    const event = prepareEvent(kind, payload);
    const found = byHash.get(event.contentHash);
    if (found !== undefined) return found;
    events.push(event);
    byHash.set(event.contentHash, events.length - 1);
    return events.length - 1;
  });
  return { events, remap };
}

/** A batch serialized and hashed: the events to append, by kind. */
export interface PreparedBatch {
  resources: PreparedEvent[];
  scopes: PreparedEvent[];
  spans: PreparedEvent[];
}

/**
 * Serializes and hashes a batch: resource events, scope events, then span events. Equal
 * resources and scopes (same content hash) become one event. Pure.
 */
export function prepare(batch: LedgerBatch): PreparedBatch {
  const { events: resources, remap: resourceMap } = dedupe(
    "resource",
    batch.resources,
  );
  const { events: scopes, remap: scopeMap } = dedupe("scope", batch.scopes);
  const spans = batch.spans.map((s) => {
    const resource = resources[resourceMap[s.resource] ?? -1];
    const scope = scopes[scopeMap[s.scope] ?? -1];
    if (resource === undefined || scope === undefined) {
      throw new Error("ledger: span references a missing resource or scope");
    }
    return prepareEvent("span", {
      resource_hash: resource.contentHash,
      scope_hash: scope.contentHash,
      span: s.span,
    });
  });
  let bytes = 0;
  for (const e of [...resources, ...scopes, ...spans]) {
    bytes += Buffer.byteLength(e.canonical);
    if (bytes > MAX_BATCH_CANONICAL_BYTES) {
      throw new LedgerLimitError("batch is too large");
    }
  }
  return { resources, scopes, spans };
}

/** A row of `evidence_event` to insert. */
export interface NewEvidenceEvent extends LedgerContext {
  seq: number;
  kind: EventKind;
  receivedAt: Date;
  eventTime: Date | null;
  traceId: string | null;
  spanId: string | null;
  contentHash: string;
  payload: JsonValue;
  hash: string;
  prevHash: string | null;
}

/**
 * The rows that extend a chain whose head is (`headSeq`, `headHash`) with `events`: each gets the
 * next `seq` and the hash that links it to the previous one. Returns them with the new head.
 */
export function chainRows(
  ctx: LedgerContext,
  events: readonly PreparedEvent[],
  head: { seq: number; hash: string | null },
  receivedAt: Date,
): { rows: NewEvidenceEvent[]; seq: number; hash: string | null } {
  let seq = head.seq;
  let prevHash = head.hash;
  const rows: NewEvidenceEvent[] = [];
  for (const e of events) {
    seq += 1;
    const hash = chainHash(
      prevHash,
      envelopeCanonical(
        { ...ctx, seq, kind: e.kind, receivedAt: receivedAt.toISOString() },
        e.canonical,
      ),
    );
    rows.push({
      tenantId: ctx.tenantId,
      projectId: ctx.projectId,
      environmentId: ctx.environmentId,
      seq,
      kind: e.kind,
      receivedAt,
      eventTime: e.eventTime,
      traceId: e.traceId,
      spanId: e.spanId,
      contentHash: e.contentHash,
      payload: e.payload,
      hash,
      prevHash,
    });
    prevHash = hash;
  }
  return { rows, seq, hash: prevHash };
}

/** A stored ledger row, as `verifyChain` reads it. */
export interface StoredEvent {
  seq: number;
  kind: string;
  receivedAt: Date;
  eventTime: Date | null;
  traceId: string | null;
  spanId: string | null;
  contentHash: string;
  payload: unknown;
  hash: string;
  prevHash: string | null;
  redactedAt: Date | null;
}

/**
 * Where `verifyChain` stands: the next seq, the hash of the last good row, the stored content
 * seen. `lenientUntil`: spans received before it may reference a resource or scope that the
 * retention cut deleted (those of the UTC day of the floor event, while a cut is half done).
 */
export interface VerifyState {
  expectedSeq: number;
  prevHash: string | null;
  seen: { resource: Set<string>; scope: Set<string> };
  lenientUntil: Date | null;
}

/** The state of a verification that starts after the floor `floor` (none: from the first row). */
export function initialVerifyState(
  floor: { seq: number; hash: string; receivedAt: Date } | undefined,
): VerifyState {
  return {
    expectedSeq: (floor?.seq ?? 0) + 1,
    prevHash: floor?.hash ?? null,
    seen: { resource: new Set(), scope: new Set() },
    lenientUntil:
      floor === undefined
        ? null
        : new Date(utcDayStart(floor.receivedAt).getTime() + 86_400_000),
  };
}

/**
 * Checks a tombstone (end-user erasure): the payload is gone, so the row is not recomputed. Its
 * stored `hash` stays in the chain because the next row's `prev_hash` must equal it (checked on
 * that row).
 */
function verifyTombstone(
  row: StoredEvent,
  state: VerifyState,
): ChainVerification | null {
  const stored = jsonValueSchema.safeParse(row.payload);
  if (
    row.kind !== "span" ||
    !stored.success ||
    canonicalJson(stored.data) !== canonicalJson(TOMBSTONE_PAYLOAD) ||
    row.traceId !== null ||
    row.spanId !== null ||
    row.eventTime !== null
  ) {
    return { ok: false, seq: row.seq, reason: "malformed tombstone" };
  }
  state.prevHash = row.hash;
  state.expectedSeq += 1;
  return null;
}

/** Checks one row against `state`; returns the failure, or null and moves `state` past the row. */
export function verifyRow(
  ctx: LedgerContext,
  row: StoredEvent,
  state: VerifyState,
): ChainVerification | null {
  const bad = (reason: string): ChainVerification => ({
    ok: false,
    seq: row.seq,
    reason,
  });
  if (row.seq !== state.expectedSeq) {
    return { ok: false, seq: state.expectedSeq, reason: "gap in seq" };
  }
  if (row.prevHash !== state.prevHash) return bad("prev_hash mismatch");
  if (row.kind !== "span" && row.kind !== "resource" && row.kind !== "scope") {
    return bad("unknown kind");
  }
  if (row.redactedAt !== null) return verifyTombstone(row, state);
  const payload = jsonValueSchema.safeParse(row.payload);
  if (!payload.success) return bad("payload is not JSON");
  const canonical = canonicalJson(payload.data);
  const hash = chainHash(
    state.prevHash,
    envelopeCanonical(
      {
        ...ctx,
        seq: row.seq,
        kind: row.kind,
        receivedAt: row.receivedAt.toISOString(),
      },
      canonical,
    ),
  );
  if (hash !== row.hash) return bad("hash mismatch");
  if (sha256Hex(canonical) !== row.contentHash) {
    return bad("content_hash mismatch");
  }
  const columns = indexColumns(row.kind, payload.data);
  if (
    columns === null ||
    columns.traceId !== row.traceId ||
    columns.spanId !== row.spanId ||
    columns.eventTime?.getTime() !== row.eventTime?.getTime()
  ) {
    return bad("indexed columns do not match the payload");
  }
  if (row.kind === "span") {
    const refs = spanPayloadSchema.parse(payload.data);
    if (
      (!state.seen.resource.has(refs.resource_hash) ||
        !state.seen.scope.has(refs.scope_hash)) &&
      (state.lenientUntil === null || row.receivedAt >= state.lenientUntil)
    ) {
      return bad("span references a missing resource or scope");
    }
  } else {
    state.seen[row.kind].add(row.contentHash);
  }
  state.prevHash = row.hash;
  state.expectedSeq += 1;
  return null;
}

/** The query with `from` raised to the floor; the same object when there is no floor or `from` is later. */
export function raisedToFloor<Q extends { from: string }>(
  query: Q,
  chain: Pick<LedgerContext, "floor">,
): Q {
  if (chain.floor === undefined) return query;
  return Date.parse(chain.floor) > Date.parse(query.from)
    ? { ...query, from: chain.floor }
    : query;
}
