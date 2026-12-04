import {
  traceDetailQuerySchema,
  traceRefParamsSchema,
} from "#shared/trace-read";
import { readTrace, parseTraceQuery } from "../../../../trace";
import { detail } from "../../../../trace/read";
export default defineEventHandler((event) =>
  readTrace(
    event,
    () => ({
      traceRef: parseTraceQuery(traceRefParamsSchema, event.context.params)
        .traceRef,
      span: parseTraceQuery(traceDetailQuerySchema, getQuery(event)).span,
    }),
    (tx, chain, _indexing, { traceRef, span }) =>
      detail(tx, chain, traceRef, span),
  ),
);
