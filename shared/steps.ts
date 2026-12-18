/** The facts of one pipeline step, shared by the run page and the provenance graph. */
import { z } from "zod";
import { isoDateTime } from "./contract/conventions";

/** An ISO 8601 time, or `""` for a step with no start time (the ingest stores none when the span has none). */
export const isoOrEmpty = isoDateTime.or(z.literal(""));

/** What a step is, as the run page and the provenance graph both show it. */
export const stepFactsSchema = z.object({
  /** Declared name, else the span name (`ingest.chunk`...). */
  name: z.string(),
  status: z.enum(["ok", "failed"]),
  /** A failed attempt a later one took over. */
  superseded: z.boolean(),
  attempt: z.number().int().nullable(),
  startedAt: isoOrEmpty,
  endedAt: isoDateTime.nullable(),
  serviceName: z.string().nullable(),
  /** Ref of the run page this step belongs to; null when it has none (a step with no pipeline in a trace that has some). */
  runRef: z.string().nullable(),
  traceId: z.string(),
  spanId: z.string(),
  /** The source and chunking keys the span declared, as received (text only). */
  declared: z.record(z.string(), z.string()),
});
