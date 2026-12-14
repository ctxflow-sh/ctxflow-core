/**
 * Writes the text of a request in the transaction of its ledger append: the rows of
 * `span_text`. «Store text» is read before the request is split ({@link projectStoresText}), so a
 * project with it off drops the content and keeps the span; the append reads it again, so a
 * switch between the two reads writes no text.
 */
import { and, eq } from "drizzle-orm";
import { project, spanText } from "../db/schema";
import type { IngestBatch } from "../ingest";
import type { AppendHook, LedgerContext } from "../ledger";
import { withTenant, dbOf } from "../utils/tenant";

/** «Store text» of the project of `chain` (false when the project is gone). One short read. */
export async function projectStoresText(
  chain: Pick<LedgerContext, "tenantId" | "projectId">,
): Promise<boolean> {
  const [row] = await withTenant(
    chain,
    (uow) => {
      const tx = dbOf(uow);
      return tx
        .select({ storeText: project.storeText })
        .from(project)
        .where(
          and(
            eq(project.tenantId, chain.tenantId),
            eq(project.id, chain.projectId),
          ),
        );
    },
    { projectId: chain.projectId },
  );
  return row?.storeText === true;
}

/** Rows per INSERT statement (12 columns each, far below the parameter limit). */
const INSERT_BATCH = 500;

/**
 * The append hook that stores the texts of `ingest`; undefined when it has none. It reads «Store
 * text» again in the transaction and writes nothing when it is off.
 */
export function textHook(
  chain: LedgerContext,
  ingest: Pick<IngestBatch, "texts">,
): AppendHook | undefined {
  const { texts } = ingest;
  if (texts.length === 0) return undefined;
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
    // `FOR SHARE`: a PATCH that switches «Store text» off waits for the appends in flight, and an
    // append that comes after it sees off and stores nothing.
    const [policy] = await tx
      .select({ storeText: project.storeText })
      .from(project)
      .where(
        and(
          eq(project.tenantId, chain.tenantId),
          eq(project.id, chain.projectId),
        ),
      )
      .for("share");
    if (policy?.storeText !== true) return;
    // Queued together on the transaction's connection: one round trip for the lot.
    const writes: PromiseLike<unknown>[] = [];
    for (let i = 0; i < rows.length; i += INSERT_BATCH) {
      writes.push(tx.insert(spanText).values(rows.slice(i, i + INSERT_BATCH)));
    }
    await Promise.all(writes);
  };
}
