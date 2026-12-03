import { tracesQuerySchema } from "#shared/trace-read";
import { readTrace, parseTraceQuery } from "../../../../trace";
import { listTraces, prepareTraceQuery } from "../../../../trace/read";
export default defineEventHandler((event) =>
  readTrace(
    event,
    (chain) => {
      const query = parseTraceQuery(tracesQuerySchema, getQuery(event));
      return {
        query,
        prepared: prepareTraceQuery(chain.environmentId, query, "trace"),
      };
    },
    async (tx, chain, indexing, { query, prepared }) => ({
      ...(await listTraces(tx, chain, query, prepared)),
      indexing,
    }),
  ),
);
