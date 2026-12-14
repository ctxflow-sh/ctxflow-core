import { defineNitroPlugin } from "nitropack/runtime";
import { ingestStaleHours } from "../utils/ingest-health";

/** Refuses to start with an invalid `CTXFLOW_INGEST_STALE_HOURS`. */
export default defineNitroPlugin(() => {
  ingestStaleHours();
});
