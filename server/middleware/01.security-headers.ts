import { defineEventHandler, setResponseHeader } from "h3";

/**
 * Security headers on every response, for both the Node and the Workers build. No page of the app
 * may be shown in a frame of another site (clickjacking), the consent page above all. The reverse
 * proxy of the Docker deploy sends `X-Frame-Options`, `Referrer-Policy` and `Strict-Transport-Security`
 * too, with the same values (`deploy/Caddyfile.*`), which replace these.
 * Browsers ignore HSTS over plain http, so local development is not affected.
 */
export default defineEventHandler((event) => {
  setResponseHeader(event, "x-frame-options", "DENY");
  setResponseHeader(event, "content-security-policy", "frame-ancestors 'none'");
  setResponseHeader(
    event,
    "strict-transport-security",
    "max-age=63072000; includeSubDomains",
  );
  setResponseHeader(event, "x-content-type-options", "nosniff");
  setResponseHeader(
    event,
    "referrer-policy",
    "strict-origin-when-cross-origin",
  );
});
