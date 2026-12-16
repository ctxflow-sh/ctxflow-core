import { defineNitroPlugin } from "nitropack/runtime";
import { parseServiceKeyMaxDays } from "../credentials/credentials.rules";
import { parseIngestLimits } from "../ingest";
import { assertAuthEnv, assertBaseUrl, authMethods } from "../http/auth";
import { assertMailEnv } from "../mail";
import { parseOAuthEnv } from "../oauth/oauth.rules";

/** Refuses to start with a weak auth secret, a missing public URL, no mail transport when email links are on, an invalid service key maximum, an invalid ingest limit or an invalid OAuth switch. */
export default defineNitroPlugin(() => {
  assertAuthEnv();
  assertBaseUrl();
  assertMailEnv(authMethods().includes("magic-link"));
  parseServiceKeyMaxDays(process.env.CTXFLOW_SERVICE_KEY_MAX_DAYS);
  parseIngestLimits(process.env);
  parseOAuthEnv(process.env);
});
