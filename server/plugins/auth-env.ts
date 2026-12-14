import { defineNitroPlugin } from "nitropack/runtime";
import { parseServiceKeyMaxDays } from "../credentials/credentials.rules";
import { assertAuthEnv, assertBaseUrl } from "../http/auth";
import { assertMailEnv } from "../mail";

/** Refuses to start with a weak auth secret, a missing public URL, no mail transport or an invalid service key maximum. */
export default defineNitroPlugin(() => {
  assertAuthEnv();
  assertBaseUrl();
  assertMailEnv();
  parseServiceKeyMaxDays(process.env.CTXFLOW_SERVICE_KEY_MAX_DAYS);
});
