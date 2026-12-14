import { defineEventHandler } from "h3";
import { assertAppDbRole } from "../utils/db-role";
import { isWorkers } from "../utils/request-scope";

/** Workers only: checks the database role on the first request of the isolate (Node: `server/plugins/db-role.ts`). */
export default defineEventHandler(async () => {
  if (!isWorkers()) return;
  await assertAppDbRole();
});
