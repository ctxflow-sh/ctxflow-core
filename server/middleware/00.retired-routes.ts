import {
  createError,
  defineEventHandler,
  getRequestURL,
  setResponseHeader,
  setResponseStatus,
} from "h3";
import { DOCS } from "#shared/docs";

/** Endpoints of the retired edge worker: the adapter control plane and its signing key. */
const RETIRED = [
  /^\/v1\/adapters(?:\/|$)/,
  /^\/api\/adapters(?:\/|$)/,
  /^\/api\/environments\/[^/]+\/adapters(?:\/|$)/,
  /^\/api\/projects\/[^/]+\/environments\/[^/]+\/adapters(?:\/|$)/,
];

/**
 * 410 Gone with a short JSON body for the endpoints of the retired worker, any method, so an old
 * worker or script gets a clear answer instead of the sign-in page of the app. The `00.` prefix
 * makes Nitro run it before the CSRF check (middleware run in file-name order); other paths pass.
 */
export default defineEventHandler((event) => {
  const { pathname } = getRequestURL(event);
  if (!RETIRED.some((r) => r.test(pathname))) return;
  const message = `The edge worker and its adapters are retired; see ${DOCS.home}`;
  // Under /api the error handler (server/error-handler.ts) puts it in the error envelope.
  if (pathname.startsWith("/api/")) {
    throw createError({ statusCode: 410, statusMessage: message });
  }
  setResponseStatus(event, 410, "Gone");
  setResponseHeader(event, "cache-control", "no-store");
  return {
    statusCode: 410,
    message,
  };
});
