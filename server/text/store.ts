/**
 * Writes the text of a request (ADR-014) in the transaction of its ledger append: the rows of
 * `span_text` and the custody mode the producer declared. «Store text» is read in the same
 * transaction, so a project switched off rolls the whole request back ({@link TextNotStored}).
 */
import { and, eq, sql } from "drizzle-orm";
import { environment, project, spanText } from "../db/schema";
import type { IngestBatch } from "../ingest";
import type { AppendHook, LedgerContext } from "../ledger";

/** The project does not store text and the request carries some: nothing is written. */
export class TextNotStored extends Error {}

/** Rows per INSERT statement (12 columns each, far below the parameter limit). */
const INSERT_BATCH = 500;

/**
 * The append hook that stores the texts and the custody mode of `ingest`; undefined when the
 * request has neither. Throws {@link TextNotStored} (after the queries, so the transaction rolls
 * back) when the project has «Store text» off and there is text.
 */
export function textHook(
  chain: LedgerContext,
  ingest: Pick<IngestBatch, "texts" | "custodyMode">,
): AppendHook | undefined {
  const { texts, custodyMode } = ingest;
  if (texts.length === 0 && custodyMode === null) return undefined;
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
          location: t.location,
          position: t.position,
          key: t.key,
          value: t.value,
          bytes: t.bytes,
          truncated: t.truncated,
        };
      }),
    );
    // Queued together on the transaction's connection: one round trip for the lot.
    const policy = tx
      .select({ storeText: project.storeText })
      .from(project)
      .where(
        and(
          eq(project.tenantId, chain.tenantId),
          eq(project.id, chain.projectId),
        ),
      );
    const writes: PromiseLike<unknown>[] = [];
    for (let i = 0; i < rows.length; i += INSERT_BATCH) {
      writes.push(tx.insert(spanText).values(rows.slice(i, i + INSERT_BATCH)));
    }
    if (custodyMode !== null) {
      writes.push(
        tx
          .update(environment)
          .set({ custodyMode })
          .where(
            and(
              eq(environment.tenantId, chain.tenantId),
              eq(environment.id, chain.environmentId),
              sql`${environment.custodyMode} is distinct from ${custodyMode}`,
            ),
          ),
      );
    }
    const [found] = await Promise.all([policy, ...writes]);
    if (rows.length > 0 && found?.[0]?.storeText !== true) {
      throw new TextNotStored();
    }
  };
}
