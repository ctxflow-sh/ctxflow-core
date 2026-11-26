/**
 * Writes the text of a request (ADR-014) in the transaction of its ledger append: the rows of
 * `span_text` and the custody mode and key ids the producer declared. «Store text» is read before the request
 * is split ({@link projectStoresText}), so a project with it off rejects content before any write;
 * the append reads it again, so a switch between the two reads rolls the request back
 * ({@link TextNotStored}).
 */
import { and, eq, or, sql, type SQL } from "drizzle-orm";
import type { CustodyMode } from "../../shared/capabilities";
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

/** What a request declared about custody; a null field was not declared and is left as it is. */
type CustodyDeclaration = Pick<IngestBatch, "custodyMode" | "custodyKeyIds">;

/** True when the request declared anything about custody. */
function declaresCustody(d: CustodyDeclaration): boolean {
  return (
    d.custodyMode !== null ||
    d.custodyKeyIds.agent !== null ||
    d.custodyKeyIds.ingestion !== null
  );
}

/**
 * Sets the declared custody mode and key ids of the environment when one of them changed (no
 * write otherwise); undefined when nothing was declared.
 */
function custodyUpdate(
  tx: TenantTx,
  chain: LedgerContext,
  declared: CustodyDeclaration,
) {
  const { custodyMode: mode, custodyKeyIds: keys } = declared;
  const set: {
    custodyMode?: CustodyMode;
    custodyKeyIdAgent?: string;
    custodyKeyIdIngestion?: string;
  } = {};
  const changed: SQL[] = [];
  if (mode !== null) {
    set.custodyMode = mode;
    changed.push(sql`${environment.custodyMode} is distinct from ${mode}`);
  }
  if (keys.agent !== null) {
    set.custodyKeyIdAgent = keys.agent;
    changed.push(
      sql`${environment.custodyKeyIdAgent} is distinct from ${keys.agent}`,
    );
  }
  if (keys.ingestion !== null) {
    set.custodyKeyIdIngestion = keys.ingestion;
    changed.push(
      sql`${environment.custodyKeyIdIngestion} is distinct from ${keys.ingestion}`,
    );
  }
  if (changed.length === 0) return undefined;
  return tx
    .update(environment)
    .set(set)
    .where(
      and(
        eq(environment.tenantId, chain.tenantId),
        eq(environment.id, chain.environmentId),
        or(...changed),
      ),
    );
}

/** Records the custody mode a request without spans declared (its own short transaction). */
export async function recordCustodyMode(
  chain: LedgerContext,
  mode: CustodyMode,
): Promise<void> {
  await withTenant(
    chain,
    async (tx) => {
      await custodyUpdate(tx, chain, {
        custodyMode: mode,
        custodyKeyIds: { agent: null, ingestion: null },
      });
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
    const custody = custodyUpdate(tx, chain, ingest);
    if (custody !== undefined) writes.push(custody);
    const [found] = await Promise.all([policy, ...writes]);
    if (rows.length > 0 && found?.[0]?.storeText !== true) {
      throw new TextNotStored();
    }
  };
}
