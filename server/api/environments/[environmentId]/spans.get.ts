import { spansQuerySchema } from "#shared/trace-read";
import { readTrace, parseTraceQuery } from "../../../trace";
import { listSpans } from "../../../trace/read";
export default defineEventHandler((event) =>
  readTrace(event, async (tx, chain, indexing) => ({
    ...(await listSpans(
      tx,
      chain,
      parseTraceQuery(spansQuerySchema, getQuery(event)),
    )),
    indexing,
  })),
);
