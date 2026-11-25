/**
 * A per-transaction memo slot whose key fixes the type of its value. Make one per kind of shared
 * read at module level (`const signals = new MemoKey<readonly SignalId[]>()`).
 */
export class MemoKey<T> {
  readonly #held = new WeakMap<object, Map<string, Promise<T>>>();

  /**
   * Runs `compute` once per `(tx, scope)` and shares its promise with later calls. `compute` is
   * started from a promise job, so it runs once whatever it returns (a lazy query builder too).
   */
  run(tx: object, scope: string, compute: () => Promise<T>): Promise<T> {
    let scopes = this.#held.get(tx);
    if (scopes === undefined) {
      scopes = new Map();
      this.#held.set(tx, scopes);
    }
    const kept = scopes.get(scope);
    if (kept !== undefined) return kept;
    const started = Promise.resolve().then(compute);
    scopes.set(scope, started);
    // A failed query aborts the transaction anyway; do not cache the failure for retries.
    started.catch(() => scopes.delete(scope));
    return started;
  }
}
