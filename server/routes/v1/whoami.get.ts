import {
  defineEventHandler,
  getRequestHeader,
  setResponseHeader,
  setResponseStatus,
} from "h3";
import { log } from "../../log";
import { resolveBearerKey } from "../../utils/api-key";
import { readWhoami } from "../../utils/whoami";

/** google.rpc.Code values, as in the OTLP error bodies of `/v1/traces`. */
const RPC_UNAUTHENTICATED = 16;
const RPC_UNAVAILABLE = 14;

/**
 * Which project and environment an API key targets, and when data last arrived there (contract:
 * `shared/whoami.ts`). Same auth as `/v1/traces` (`Authorization: Bearer`): 401 for a missing,
 * malformed, unknown or revoked key. Read-only; it ingests nothing and does not touch
 * `last_used_at`. Outside `/api/`, so the CSRF middleware does not apply (no cookies are read).
 */
export default defineEventHandler(async (event) => {
  // The answer is about one key and one moment: no cache or proxy may keep it.
  setResponseHeader(event, "cache-control", "no-store");
  try {
    const key = await resolveBearerKey(
      getRequestHeader(event, "authorization"),
    );
    if (key === null) {
      setResponseStatus(event, 401);
      setResponseHeader(event, "www-authenticate", "Bearer");
      return { code: RPC_UNAUTHENTICATED, message: "unauthenticated" };
    }
    return await readWhoami(key);
  } catch (error) {
    log.error("whoami: unavailable", { route: "/v1/whoami" }, error);
    setResponseStatus(event, 503);
    return { code: RPC_UNAVAILABLE, message: "temporarily unavailable" };
  }
});
