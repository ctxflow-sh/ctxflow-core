/** Pure rules of the stored text: the `span_text` rows of an ingest batch. */
import type { IngestBatch } from "../ingest";
import type { LedgerContext } from "../ledger";

type TextItem = IngestBatch["texts"][number]["texts"][number];

/** One `span_text` row to insert (12 columns plus the omitted-keys note). */
export interface SpanTextRow {
  tenantId: string;
  projectId: string;
  environmentId: string;
  seq: number;
  traceId: string;
  spanId: string;
  startedAt: Date | null;
  location: TextItem["location"];
  position: number;
  key: string;
  value: string | null;
  bytes: number;
  truncated: boolean;
  omittedKeys: string[] | null;
}

/** The rows of the texts of `ingest`, each with the `seq` its span got in the append. */
export function textRows(
  chain: LedgerContext,
  texts: IngestBatch["texts"],
  spanSeqs: readonly number[],
): SpanTextRow[] {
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
