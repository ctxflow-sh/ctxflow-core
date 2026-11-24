import { AsyncLocalStorage } from "node:async_hooks";

/**
 * Per-request scope for runtimes that forbid sharing I/O objects between requests
 * (Cloudflare Workers). On Node there is no scope: `perRequest` is a process singleton and
 * `background` just runs the work.
 */
interface Scope {
  cleanups: Array<() => Promise<unknown> | unknown>;
  pending: Set<Promise<unknown>>;
  waitUntil: ((promise: Promise<unknown>) => void) | undefined;
}

const storage = new AsyncLocalStorage<Scope>();

/** True inside a Cloudflare Worker (`navigator.userAgent` is `Cloudflare-Workers`). */
export function isWorkers(): boolean {
  return (
    typeof navigator !== "undefined" &&
    navigator.userAgent === "Cloudflare-Workers"
  );
}

/**
 * Wraps `factory` so that it is built once per request on Workers (inside `runInScope`) and
 * once per process on Node. Use it for anything that holds a socket: DB clients, auth adapters.
 */
export function perRequest<T>(factory: () => T): () => T {
  let singleton: { value: T } | undefined;
  const perScope = new WeakMap<Scope, { value: T }>();
  return () => {
    const scope = isWorkers() ? storage.getStore() : undefined;
    if (isWorkers() && scope === undefined) {
      throw new Error("request-scope: no active request scope on Workers");
    }
    if (scope === undefined) {
      singleton ??= { value: factory() };
      return singleton.value;
    }
    let held = perScope.get(scope);
    if (held === undefined) {
      held = { value: factory() };
      perScope.set(scope, held);
    }
    return held.value;
  };
}

/** Registers a cleanup (e.g. closing a DB client) for the end of the current scope; no-op on Node. */
export function onScopeEnd(cleanup: () => Promise<unknown> | unknown): void {
  storage.getStore()?.cleanups.push(cleanup);
}

/**
 * Keeps work that outlives the response alive: on Workers it is handed to `waitUntil` and the
 * scope (and its DB client) stays open until it settles; on Node it is left alone.
 */
export function background(promise: Promise<unknown>): void {
  const scope = storage.getStore();
  if (scope === undefined) return;
  const tracked = promise.catch(() => {});
  scope.pending.add(tracked);
  void tracked.finally(() => scope.pending.delete(tracked));
  scope.waitUntil?.(tracked);
}

/** Waits for the background work of a scope (including work it starts meanwhile), then runs the cleanups. */
async function drain(scope: Scope): Promise<void> {
  while (scope.pending.size > 0) await Promise.all([...scope.pending]);
  await Promise.allSettled(scope.cleanups.map(async (cleanup) => cleanup()));
}

/**
 * Runs `fn` in a fresh request scope on Workers (no-op wrapper on Node). When `waitUntil` is
 * given the scope is drained after `fn` through it, so the response is not delayed; without it
 * (scheduled tasks) the drain is awaited before returning.
 */
export async function runInScope<T>(
  fn: () => Promise<T>,
  waitUntil?: (promise: Promise<unknown>) => void,
): Promise<T> {
  // Nested (internal fetch) calls share the scope of the request that made them.
  if (!isWorkers() || storage.getStore() !== undefined) return fn();
  const scope: Scope = {
    cleanups: [],
    pending: new Set(),
    waitUntil,
  };
  try {
    return await storage.run(scope, fn);
  } finally {
    // Through `waitUntil` the response is not delayed; without it the caller waits.
    if (waitUntil) waitUntil(drain(scope));
    else await drain(scope);
  }
}
