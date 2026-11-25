/** Per-transaction memo: `compute` runs once per `(tx, key)`; later calls share its promise. */
const txMemo = new WeakMap<object, Map<string, Promise<unknown>>>();
export function memoPerTx<T>(
  tx: object,
  key: string,
  compute: () => Promise<T>,
): Promise<T> {
  let entries = txMemo.get(tx);
  if (entries === undefined) {
    entries = new Map();
    txMemo.set(tx, entries);
  }
  let held = entries.get(key) as Promise<T> | undefined;
  if (held === undefined) {
    held = compute();
    entries.set(key, held);
    // A failed query aborts the transaction anyway; do not cache the failure for retries.
    held.catch(() => entries.delete(key));
  }
  return held;
}
