import { defineEventHandler } from "h3";
import { assertSchemaVersion } from "../utils/schema-version";
import { isWorkers } from "../utils/request-scope";

/** Workers only: checks the schema version on the first request of the isolate (Node: `server/plugins/schema-version.ts`). */
export default defineEventHandler(async () => {
  if (!isWorkers()) return;
  await assertSchemaVersion();
});
