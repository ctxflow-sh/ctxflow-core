import { defineNitroPlugin } from "nitropack/runtime";
import { assertAuthEnv, assertBaseUrl } from "../http/auth";
import { assertMailEnv } from "../mail";

/** Refuses to start with a weak auth secret, a missing public URL or without a mail transport. */
export default defineNitroPlugin(() => {
  assertAuthEnv();
  assertBaseUrl();
  assertMailEnv();
});
