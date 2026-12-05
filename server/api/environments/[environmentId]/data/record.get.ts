import { environmentParamsSchema } from "#shared/agent-read";
import {
  recordDetailQuerySchema,
  type RecordDetail,
} from "#shared/record-detail";
import { readRecordDetail } from "../../../../analytics/record-detail";

/**
 * One record: its latest facts, its writes newest first (version, writer, the turn and tool, the
 * steps around the write and the call that caused it) and the turns that read it. `source` and `id`
 * name the record as stored. 404 when nothing wrote or read it. Ids, versions and names only.
 */
export default defineEventHandler(async (event): Promise<RecordDetail> => {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId } = await getValidatedRouterParams(
    event,
    environmentParamsSchema.parse,
  );
  const query = await getValidatedQuery(event, recordDetailQuerySchema.parse);
  const detail = await withEnvironment(
    ctx,
    environmentId,
    (tx, chain) => readRecordDetail(tx, chain, query),
    { snapshot: true },
  );
  if (detail === null) {
    throw createError({ statusCode: 404, statusMessage: "Record not found" });
  }
  return detail;
});
