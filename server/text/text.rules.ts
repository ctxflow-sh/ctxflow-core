/** Pure rules of the stored text: the `span_text` rows of an ingest batch. */
import type { IngestBatch } from "../ingest";
import type { LedgerContext } from "../ledger";

/** The rows of the texts of `ingest`, each with the `seq` its span got in the append. */
export function textRows(
  chain: LedgerContext,
  texts: IngestBatch["texts"],
  spanSeqs: readonly number[],
) {
  return texts.flatMap((span) =>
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
}
