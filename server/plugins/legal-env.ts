import { defineNitroPlugin } from "nitropack/runtime";
import { legalLinks } from "../utils/legal";

/** Refuses to start with an invalid `CTXFLOW_LEGAL_*` configuration. */
export default defineNitroPlugin(() => {
  legalLinks();
});
