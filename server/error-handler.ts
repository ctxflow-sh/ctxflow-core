import { defineNitroErrorHandler } from "nitropack/runtime";
import { getRequestURL, send, setResponseHeaders, setResponseStatus } from "h3";
import { toEnvelope } from "./orpc/infra/envelope";

/** `/api` and below, except Better Auth (`/api/auth`), which speaks its own error format. */
const ENVELOPE_PATH = /^\/api(?:\/(?!auth(?:\/|$))|$)/;

/**
 * One error shape for `/api`: the JSON of an oRPC error. Procedures already answer in it; this
 * handler puts the rest in it: the CSRF guard, a route that does not exist, an h3 handler that has
 * not moved to the contract yet, and any unexpected failure. Everything else (`/v1/*` with its OTLP
 * status body, `/api/auth/**`, the app) goes on to Nitro's default handler.
 */
export default defineNitroErrorHandler((error, event) => {
  if (!ENVELOPE_PATH.test(getRequestURL(event).pathname)) return;
  const envelope = toEnvelope(error);
  setResponseStatus(event, envelope.status);
  setResponseHeaders(event, {
    "content-type": "application/json",
    "cache-control": "private, no-store",
    "x-content-type-options": "nosniff",
  });
  return send(event, JSON.stringify(envelope));
});
