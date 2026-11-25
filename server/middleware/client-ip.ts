import { resolveClientIp } from "../auth/client-ip";

/**
 * Resolves the client address once per incoming request into `event.context.clientIp` (headers only, the body stays unread). The
 * in-process session load of SSR shares that context, so it keeps the address although the
 * inner request has no proxy header and no socket. Clients cannot set the context.
 */
export default defineEventHandler((event) => {
  if (event.context.clientIp !== undefined) return;
  event.context.clientIp = resolveClientIp(
    (name) => getRequestHeader(event, name),
    getRequestIP(event),
  );
});
