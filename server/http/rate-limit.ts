import { createError } from "h3";
import type { H3Event } from "h3";

interface Window {
  start: number;
  count: number;
}

/** Windows kept per node: past it the oldest are dropped, so the map cannot grow without bound. */
const MAX_KEYS = 10_000;
const windows = new Map<string, Window>();

/**
 * Simple fixed-window limit, in memory and per node (per isolate on Workers): throws 429 once `key`
 * was used more than `max` times in `windowMs`. With several nodes the effective limit is `max` per
 * node. Keyed by the client address: behind a proxy `CTXFLOW_TRUSTED_IP_HEADER` must be set,
 * otherwise every client shares the address of the proxy and so one bucket. Meant for cheap
 * protection of an unauthenticated route, not for billing-grade accounting.
 */
export function limitRate(key: string, max: number, windowMs: number): void {
  const now = Date.now();
  const current = windows.get(key);
  if (current === undefined || now - current.start >= windowMs) {
    for (const oldest of windows.keys()) {
      if (windows.size < MAX_KEYS) break;
      windows.delete(oldest);
    }
    windows.set(key, { start: now, count: 1 });
    return;
  }
  current.count += 1;
  if (current.count > max) {
    throw createError({ statusCode: 429, statusMessage: "Too many requests" });
  }
}

/** The address of the caller, as the `client-ip` middleware resolved it. */
export function clientKey(event: H3Event): string {
  return event.context.clientIp ?? "unknown";
}
