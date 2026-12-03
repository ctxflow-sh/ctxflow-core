import { tracesQuerySchema } from "#shared/trace-read";
import { readTrace, parseTraceQuery } from "../../../../trace";
import { listTraces } from "../../../../trace/read";
export default defineEventHandler((event) =>
  readTrace(event, async (tx, chain, indexing) => ({
    ...(await listTraces(
      tx,
      chain,
      parseTraceQuery(tracesQuerySchema, getQuery(event)),
    )),
    indexing,
  })),
);
