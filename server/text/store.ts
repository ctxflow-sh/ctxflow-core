/**
 * Writes the text of a request (ADR-014) in the transaction of its ledger append: the rows of
 * `span_text` and the custody mode and key ids the producer declared. «Store text» is read before the request
 * is split ({@link projectStoresText}), so a project with it off rejects content before any write;
 * the append reads it again, so a switch between the two reads rolls the request back
 * ({@link TextNotStored}).
 */
import { and, eq, sql } from "drizzle-orm";
import { environment, project, spanText } from "../db/schema";
import type { IngestBatch } from "../ingest";
import type { AppendHook, LedgerContext } from "../ledger";
import { withTenant, type TenantTx } from "../utils/tenant";

/** «Store text» of the project of `chain` (false when the project is gone). One short read. */
export async function projectStoresText(
  chain: Pick<LedgerContext, "tenantId" | "projectId">,
): Promise<boolean> {
  const [row] = await withTenant(
    chain,
    (tx) =>
      tx
        .select({ storeText: project.storeText })
        .from(project)
        .where(
          and(
            eq(project.tenantId, chain.tenantId),
            eq(project.id, chain.projectId),
          ),
        ),
    { projectId: chain.projectId },
  );
  return row?.storeText === true;
}

/** What a request declared about custody: its mode (null: not declared) and its key ids. */
type CustodyDeclaration = Pick<IngestBatch, "custodyMode" | "custodyKeyIds">;

/** True when the request declared anything about custody. */
function declaresCustody(d: CustodyDeclaration): boolean {
  return d.custodyMode !== null || d.custodyKeyIds.length > 0;
}

/** Key ids not declared for this long are dropped from `environment.custody_keys` on the next write. */
const KEY_PRUNE_AFTER = sql`interval '30 days'`;
/** The last-seen time of a key id is written at most this often (one write per id and hour). */
const KEY_TOUCH_EVERY = sql`interval '1 hour'`;
/** Most key ids an environment keeps: a new id evicts the one seen longest ago. */
const MAX_KEYS_PER_ENVIRONMENT = 64;

/** The writes that record what a request declared about custody; none when nothing changes. */
function custodyWrites(
  tx: TenantTx,
  chain: LedgerContext,
  declared: CustodyDeclaration,
): PromiseLike<unknown>[] {
  const own = and(
    eq(environment.tenantId, chain.tenantId),
    eq(environment.id, chain.environmentId),
  );
  const writes: PromiseLike<unknown>[] = [];
  const mode = declared.custodyMode;
  if (mode !== null) {
    writes.push(
      tx
        .update(environment)
        .set({ custodyMode: mode })
        .where(
          and(own, sql`${environment.custodyMode} is distinct from ${mode}`),
        ),
    );
  }
  for (const keyId of declared.custodyKeyIds) {
    // The ids not seen for 30 days are pruned first; of the rest, the newest ones are kept so
    // that this id fits within the limit (the oldest last-seen goes), then it is set to now.
    // Skipped while this id was seen within the hour.
    const keys = environment.custodyKeys;
    const seen = sql`(e.value #>> '{}')::timestamptz`;
    writes.push(
      tx
        .update(environment)
        .set({
          custodyKeys: sql`(select coalesce(jsonb_object_agg(k.key, k.value), '{}'::jsonb)
            from (select e.key, e.value from jsonb_each(${keys}) e
              where e.key <> ${keyId}::text and ${seen} > now() - ${KEY_PRUNE_AFTER}
              order by ${seen} desc limit ${MAX_KEYS_PER_ENVIRONMENT - 1}) k)
            || jsonb_build_object(${keyId}::text, to_jsonb(now()))`,
        })
        .where(
          and(
            own,
            sql`(${keys} ->> ${keyId}::text) is null
              or (${keys} ->> ${keyId}::text)::timestamptz < now() - ${KEY_TOUCH_EVERY}`,
          ),
        ),
    );
  }
  return writes;
}

/** Records the custody a request without spans declared (its own short transaction). */
export async function recordCustody(
  chain: LedgerContext,
  declared: CustodyDeclaration,
): Promise<void> {
  if (!declaresCustody(declared)) return;
  await withTenant(
    chain,
    async (tx) => {
      await Promise.all(custodyWrites(tx, chain, declared));
    },
    { projectId: chain.projectId },
  );
}

/** The project does not store text and the request carries some: nothing is written. */
export class TextNotStored extends Error {}

/** Rows per INSERT statement (12 columns each, far below the parameter limit). */
const INSERT_BATCH = 500;

/**
 * The append hook that stores the texts and the custody declaration (mode, key ids) of `ingest`;
 * undefined when the request has neither. Throws {@link TextNotStored} (after the queries, so the transaction rolls
 * back) when the project has «Store text» off and there is text.
 */
export function textHook(
  chain: LedgerContext,
  ingest: Pick<IngestBatch, "texts" | "custodyMode" | "custodyKeyIds">,
): AppendHook | undefined {
  const { texts } = ingest;
  if (texts.length === 0 && !declaresCustody(ingest)) return undefined;
  return async (tx, spanSeqs) => {
    const rows: (typeof spanText.$inferInsert)[] = texts.flatMap((span) =>
      span.texts.map((t) => {
        const seq = spanSeqs[span.span];
        if (seq === undefined) throw new Error("text: span without a seq");
        return {
          tenantId: chain.tenantId,
          projectId: chain.projectId,
          environmentId: chain.environmentId,
          seq,
          traceId: span.traceId,
          spanId: span.spanId,
          startedAt: span.startedAt,
          location: t.location,
          position: t.position,
          key: t.key,
          value: t.value,
          bytes: t.bytes,
          truncated: t.truncated,
          omittedKeys: t.omittedKeys ?? null,
        };
      }),
    );
    // Queued together on the transaction's connection: one round trip for the lot. `FOR SHARE`:
    // a PATCH that switches «Store text» off waits for the appends in flight, and an append that
    // comes after it sees off.
    const policy = tx
      .select({ storeText: project.storeText })
      .from(project)
      .where(
        and(
          eq(project.tenantId, chain.tenantId),
          eq(project.id, chain.projectId),
        ),
      )
      .for("share");
    const writes: PromiseLike<unknown>[] = [];
    for (let i = 0; i < rows.length; i += INSERT_BATCH) {
      writes.push(tx.insert(spanText).values(rows.slice(i, i + INSERT_BATCH)));
    }
    writes.push(...custodyWrites(tx, chain, ingest));
    const [found] = await Promise.all([policy, ...writes]);
    if (rows.length > 0 && found?.[0]?.storeText !== true) {
      throw new TextNotStored();
    }
  };
}
