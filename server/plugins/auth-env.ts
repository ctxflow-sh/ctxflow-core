import { assertAuthEnv } from "../auth";

/** Refuses to start with a weak or missing auth secret. */
export default defineNitroPlugin(() => {
  assertAuthEnv();
});
