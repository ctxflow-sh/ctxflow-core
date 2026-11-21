/**
 * Normalizer runner (M06 T2, P6): reads the evidence ledger of one chain after the cursor, in
 * `seq` order, rebuilds the traces it touches with the adapters and writes the canonical
 * entities idempotently. Entities are a function of the ledger, so running it again over the
 * same chain changes nothing. One transaction per batch writes the entities and moves the cursor
 * together; the cursor row is locked `FOR UPDATE`, so two normalizers of one chain (the hook and
 * the sweep) never overlap.
 */
import { and, asc, eq, gt, inArray, lte } from "drizzle-orm";
import { evidenceEvent, normalizeCursor } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { describeError } from "../utils/db-errors";
import { withTenant, type TenantTx } from "../utils/tenant";
import { probeAdapter } from "./adapters/probe";
import { dedup, mergeByKey } from "./dedup";
import { AdapterRegistry } from "./registry";
import { writeEntities } from "./store";
import {
  Attributes,
  emptyEntities,
  resourcePayloadSchema,
  scopePayloadSchema,
  spanEventSchema,
  type AdapterInput,
  type Entities,
  type ResourcePayload,
  type ScopePayload,
} from "./types";

/** Adapters of the running core. T3-T5 add the real ones. */
export const defaultRegistry = new AdapterRegistry([probeAdapter]);

export interface NormalizeOptions {
  /** Ledger events read per transaction. */
  batchSize?: number;
  registry?: AdapterRegistry;
}

export interface NormalizeResult {
  /** Ledger events consumed (spans, resources and scopes). */
  events: number;
  /** Cursor after the run: last `seq` normalized. */
  cursor: number;
}

const DEFAULT_BATCH = 500;

function chainWhere(chain: LedgerContext) {
  return and(
    eq(evidenceEvent.tenantId, chain.tenantId),
    eq(evidenceEvent.projectId, chain.projectId),
    eq(evidenceEvent.environmentId, chain.environmentId),
  );
}

/** Reads the resource and scope payloads that the span events reference. */
async function loadContent(
  tx: TenantTx,
  chain: LedgerContext,
  hashes: readonly string[],
): Promise<{
  resources: Map<string, ResourcePayload>;
  scopes: Map<string, ScopePayload>;
}> {
  const resources = new Map<string, ResourcePayload>();
  const scopes = new Map<string, ScopePayload>();
  if (hashes.length === 0) return { resources, scopes };
  const rows = await tx
    .select({
      kind: evidenceEvent.kind,
      hash: evidenceEvent.contentHash,
      payload: evidenceEvent.payload,
    })
    .from(evidenceEvent)
    .where(
      and(
        chainWhere(chain),
        inArray(evidenceEvent.kind, ["resource", "scope"]),
        inArray(evidenceEvent.contentHash, [...hashes]),
      ),
    );
  for (const row of rows) {
    if (row.kind === "resource") {
      const parsed = resourcePayloadSchema.safeParse(row.payload);
      if (parsed.success) resources.set(row.hash, parsed.data);
    } else {
      const parsed = scopePayloadSchema.safeParse(row.payload);
      if (parsed.success) scopes.set(row.hash, parsed.data);
    }
  }
  return { resources, scopes };
}

/** One batch in one transaction. Returns null when there is nothing after the cursor. */
async function normalizeBatch(
  chain: LedgerContext,
  options: Required<NormalizeOptions>,
): Promise<NormalizeResult | null> {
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
      const [cursor] = await tx
        .select({ lastSeq: normalizeCursor.lastSeq })
        .from(normalizeCursor)
        .where(
          and(
            eq(normalizeCursor.tenantId, chain.tenantId),
            eq(normalizeCursor.projectId, chain.projectId),
            eq(normalizeCursor.environmentId, chain.environmentId),
          ),
        )
        .for("update");
      if (cursor === undefined) throw new Error("normalize: cursor missing");

      const batch = await tx
        .select({
          seq: evidenceEvent.seq,
          kind: evidenceEvent.kind,
          traceId: evidenceEvent.traceId,
        })
        .from(evidenceEvent)
        .where(and(chainWhere(chain), gt(evidenceEvent.seq, cursor.lastSeq)))
        .orderBy(asc(evidenceEvent.seq))
        .limit(options.batchSize);
      const last = batch.at(-1);
      if (last === undefined) return null;

      // Traces touched by the batch are rebuilt from ALL their spans up to the end of the batch,
      // so a trace that straddles two batches gives the same result as one that does not.
      const traceIds = [
        ...new Set(
          batch.flatMap((e) =>
            e.kind === "span" && e.traceId !== null ? [e.traceId] : [],
          ),
        ),
      ];
      const spanRows =
        traceIds.length === 0
          ? []
          : await tx
              .select({
                seq: evidenceEvent.seq,
                payload: evidenceEvent.payload,
              })
              .from(evidenceEvent)
              .where(
                and(
                  chainWhere(chain),
                  eq(evidenceEvent.kind, "span"),
                  inArray(evidenceEvent.traceId, traceIds),
                  lte(evidenceEvent.seq, last.seq),
                ),
              )
              .orderBy(asc(evidenceEvent.seq));
      const events = spanRows.flatMap((row) => {
        const parsed = spanEventSchema.safeParse(row.payload);
        if (parsed.success) return [{ seq: row.seq, ...parsed.data }];
        console.error(`normalize: span event ${row.seq} is not readable`);
        return [];
      });
      const content = await loadContent(
        tx,
        chain,
        events.flatMap((e) => [e.resource_hash, e.scope_hash]),
      );

      const perTrace = new Map<string, Entities[]>();
      for (const event of events) {
        const resource = content.resources.get(event.resource_hash);
        const scope = content.scopes.get(event.scope_hash);
        if (resource === undefined || scope === undefined) {
          console.error(`normalize: span event ${event.seq} lacks its context`);
          continue;
        }
        const input: AdapterInput = {
          seq: event.seq,
          span: event.span,
          resource,
          scope,
          spanAttributes: new Attributes(event.span.attributes),
          resourceAttributes: new Attributes(resource.attributes),
        };
        const drafts = perTrace.get(event.span.traceId) ?? [];
        for (const adapter of options.registry.select(input)) {
          try {
            drafts.push(adapter.normalize(input));
          } catch (error) {
            // A failing adapter must not stop the chain; the span is skipped until the
            // adapter is fixed and the cursor reset (derived data is recomputable).
            console.error(
              `normalize: adapter ${adapter.name}@${adapter.version} failed on event ${event.seq} (${describeError(error)})`,
            );
          }
        }
        perTrace.set(event.span.traceId, drafts);
      }

      const merged = emptyEntities();
      for (const drafts of perTrace.values()) {
        const trace = dedup(drafts);
        merged.agents.push(...trace.agents);
        merged.principals.push(...trace.principals);
        merged.conversations.push(...trace.conversations);
        merged.turns.push(...trace.turns);
        merged.toolCalls.push(...trace.toolCalls);
        merged.contextItems.push(...trace.contextItems);
        merged.signals.push(...trace.signals);
      }
      merged.agents = mergeByKey(merged.agents, (a) => a.serviceName);
      merged.principals = mergeByKey(merged.principals, (p) => p.userRef);
      await writeEntities(tx, chain, traceIds, merged);

      await tx
        .update(normalizeCursor)
        .set({ lastSeq: last.seq, updatedAt: new Date() })
        .where(
          and(
            eq(normalizeCursor.tenantId, chain.tenantId),
            eq(normalizeCursor.projectId, chain.projectId),
            eq(normalizeCursor.environmentId, chain.environmentId),
          ),
        );
      return { events: batch.length, cursor: last.seq };
    },
    { projectId: chain.projectId },
  );
}

/**
 * Normalizes every ledger event of the chain after its cursor, batch by batch. Safe to call
 * concurrently and repeatedly: a second call over the same chain changes no row.
 */
export async function normalizeChain(
  chain: LedgerContext,
  options: NormalizeOptions = {},
): Promise<NormalizeResult> {
  const resolved: Required<NormalizeOptions> = {
    batchSize: options.batchSize ?? DEFAULT_BATCH,
    registry: options.registry ?? defaultRegistry,
  };
  let events = 0;
  let cursor = 0;
  for (;;) {
    const result = await normalizeBatch(chain, resolved);
    if (result === null) break;
    events += result.events;
    cursor = result.cursor;
  }
  if (cursor === 0) cursor = await currentCursor(chain);
  return { events, cursor };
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
