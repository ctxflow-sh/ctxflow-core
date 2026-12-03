import { traceRefParamsSchema } from "#shared/trace-read";
import { readTrace, parseTraceQuery } from "../../../../trace";
import { detail } from "../../../../trace/read";
export default defineEventHandler((event) =>
  readTrace(
    event,
    () => parseTraceQuery(traceRefParamsSchema, event.context.params).traceRef,
    (tx, chain, _indexing, traceRef) => detail(tx, chain, traceRef),
  ),
);
