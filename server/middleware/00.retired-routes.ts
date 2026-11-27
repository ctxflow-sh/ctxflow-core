import { DOCS } from "#shared/docs";

/** Endpoints of the retired edge worker (ADR-013): the adapter control plane and its signing key. */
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
  setResponseStatus(event, 410, "Gone");
  setResponseHeader(event, "cache-control", "no-store");
  return {
    statusCode: 410,
    message: `The edge worker and its adapters are retired (ADR-013); see ${DOCS.home}`,
  };
});
