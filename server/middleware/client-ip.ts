import { defineEventHandler, getRequestHeader, getRequestIP } from "h3";
import { resolveClientIp } from "../auth/client-ip";

/**
 * Resolves the client address once per incoming request into `event.context.clientIp` (headers
 * only, the body stays unread). The SSR session load is an in-process fetch with no socket and
 * no proxy header of its own on Node. Nitro hands the parent's `event.context` to the inner
 * event and spreads its `_platform` entries into the inner context, so the address is also
 * published under `_platform`; the inner run of this middleware then finds it already set.
 * Clients cannot set the context.
 */
export default defineEventHandler((event) => {
  event.context.clientIp ??= resolveClientIp(
    (name) => getRequestHeader(event, name),
    getRequestIP(event),
  );
  event.context._platform = {
    ...event.context._platform,
    clientIp: event.context.clientIp,
  };
});
