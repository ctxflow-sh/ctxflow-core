import { traceRefParamsSchema } from "#shared/trace-read";
import { readTrace, parseTraceQuery } from "../../../../trace";
import { detail } from "../../../../trace/read";
export default defineEventHandler((event) =>
  readTrace(event, async (tx, chain) =>
    detail(
      tx,
      chain,
      parseTraceQuery(traceRefParamsSchema, event.context.params).traceRef,
    ),
  ),
);
