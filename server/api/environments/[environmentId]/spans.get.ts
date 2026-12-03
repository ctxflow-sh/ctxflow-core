import { spansQuerySchema } from "#shared/trace-read";
import { readTrace, parseTraceQuery } from "../../../trace";
import { listSpans, prepareTraceQuery } from "../../../trace/read";
export default defineEventHandler((event) =>
  readTrace(
    event,
    async (tx, chain) => {
      const query = parseTraceQuery(spansQuerySchema, getQuery(event));
      return {
        query,
        prepared: await prepareTraceQuery(tx, chain, query, "span"),
      };
    },
    async (tx, chain, indexing, { query, prepared }) => ({
      ...(await listSpans(tx, chain, query, prepared)),
      indexing,
    }),
  ),
);
