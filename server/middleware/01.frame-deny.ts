import { defineEventHandler, setResponseHeader } from "h3";

/**
 * No page of the app may be shown in a frame of another site (clickjacking), the consent page above
 * all. Set on every response, for both the Node and the Workers build; the reverse proxy of the
 * Docker deploy sends the same `X-Frame-Options: DENY`, which replaces this value with an equal one.
 */
export default defineEventHandler((event) => {
  setResponseHeader(event, "x-frame-options", "DENY");
  setResponseHeader(event, "content-security-policy", "frame-ancestors 'none'");
});
