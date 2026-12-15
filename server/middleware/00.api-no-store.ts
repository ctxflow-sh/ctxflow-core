import { defineEventHandler, getRequestURL, setResponseHeader } from "h3";

/**
 * Every response under `/api` (oRPC, Better Auth, the h3 routes kept there, error envelopes) is
 * per-tenant and authenticated, so no CDN, proxy or browser cache may store it. The header is set
 * before the handler runs; it sorts before `00.retired-routes` so even its 410 carries it. The
 * error handler repeats it for `/api` in case a failure skips this middleware. `/v1/*` and the app
 * keep their own caching rules.
 */
const API_PATH = /^\/api(?:\/|$)/;

export default defineEventHandler((event) => {
  if (!API_PATH.test(getRequestURL(event).pathname)) return;
  setResponseHeader(event, "cache-control", "private, no-store");
});
