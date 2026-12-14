import { defineNitroPlugin } from "nitropack/runtime";
import { databaseUrl } from "../utils/db";
import { isWorkers } from "../utils/request-scope";

/** Refuses to start on Node without `CTXFLOW_DATABASE_URL` (Workers use the Hyperdrive binding). */
export default defineNitroPlugin(() => {
  if (!isWorkers()) databaseUrl();
});
