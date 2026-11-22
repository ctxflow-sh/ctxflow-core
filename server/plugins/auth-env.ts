import { assertAuthEnv } from "../auth";
import { assertMailEnv } from "../mail";

/** Refuses to start with a weak auth secret or without a mail transport. */
export default defineNitroPlugin(() => {
  assertAuthEnv();
  assertMailEnv();
});
