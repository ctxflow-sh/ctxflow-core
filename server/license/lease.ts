import type { useDb } from "../utils/db";
import { and, eq, isNull, lt, or, sql } from "drizzle-orm";
import { instance } from "../db/schema";
import { log } from "../log";

type Db = ReturnType<typeof useDb>;

/**
 * Runs `fn` while holding the lease on the license server calls, or returns `{ held: false }` when
 * another node holds it. The lease is a row with a deadline (2 minutes), not an advisory lock, and
 * nothing here runs inside a transaction: Hyperdrive pools by transaction and the HTTP call must not
 * sit in one. `fn` gets the owner token; the writes it makes must be guarded by `lock_owner = owner`.
 * The instance row must exist.
 */
export async function withLease<T>(
  db: Db,
  fn: (owner: string) => Promise<T>,
): Promise<{ held: true; value: T } | { held: false }> {
  const owner = crypto.randomUUID();
  const taken = await db
    .update(instance)
    .set({ lockUntil: sql`now() + interval '2 minutes'`, lockOwner: owner })
    .where(
      and(
        eq(instance.singleton, true),
        or(isNull(instance.lockUntil), lt(instance.lockUntil, sql`now()`)),
      ),
    )
    .returning({ id: instance.id });
  if (taken.length === 0) return { held: false };
  try {
    return { held: true, value: await fn(owner) };
  } finally {
    // A failed release only means the lease runs out by its deadline.
    await db
      .update(instance)
      .set({ lockUntil: null, lockOwner: null })
      .where(and(eq(instance.singleton, true), eq(instance.lockOwner, owner)))
      .catch((error: unknown) =>
        log.error("license.lease_release_failed", {}, error),
      );
  }
}
