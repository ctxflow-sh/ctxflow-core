import { sql } from "drizzle-orm";
import {
  bigint,
  boolean,
  check,
  integer,
  pgSchema,
  text,
  timestamp,
} from "drizzle-orm/pg-core";
import { organization } from "./auth";

/**
 * The license tables live in their own Postgres schema. Product tables never join them: the license
 * state is read through `server/license` and `server/entitlements` only.
 */
export const licensing = pgSchema("licensing");

/**
 * The deployment itself, one row per database (not per process): every replica reads the same
 * `id`. Not a tenant table, so it has no RLS. `singleton` makes a second row impossible, which
 * is what lets `insert ... on conflict do nothing` create the id exactly once.
 */
export const instance = licensing.table(
  "instance",
  {
    singleton: boolean("singleton").primaryKey().default(true),
    /** `inst_...`, generated at the first start. */
    id: text("id").notNull(),
    /** Highest clock reading seen (epoch seconds): the license state never goes back in time. */
    maxSeenNow: bigint("max_seen_now", { mode: "number" }).notNull().default(0),
    /** Lease on the license server calls (a row with a deadline, not an advisory lock). */
    lockUntil: timestamp("lock_until", { withTimezone: true }),
    lockOwner: text("lock_owner"),
    /** Last failed call to the license server: the next retry waits an hour from it. */
    lastAttemptAt: timestamp("last_attempt_at", { withTimezone: true }),
    /** `server_time` minus the local clock at the last grant (seconds); positive when the core is behind. */
    clockSkewSeconds: integer("clock_skew_seconds"),
    createdAt: timestamp("created_at", { withTimezone: true })
      .notNull()
      .defaultNow(),
  },
  (t) => [check("instance_singleton_ck", sql`${t.singleton}`)],
);

/** The cert of the instance, as received (raw JSON text), and the renewal token that goes with it. */
export const instanceLicense = licensing.table(
  "instance_license",
  {
    singleton: boolean("singleton").primaryKey().default(true),
    certRaw: text("cert_raw").notNull(),
    licenseId: text("license_id").notNull(),
    /** `iat` of the stored cert (epoch seconds): an older cert of the same license is refused. */
    iat: bigint("iat", { mode: "number" }).notNull(),
    renewalToken: text("renewal_token"),
    /** Local time of the last activation or renewal; the next renewal is due 7 days after it. */
    lastRenewedAt: timestamp("last_renewed_at", { withTimezone: true }),
    updatedAt: timestamp("updated_at", { withTimezone: true })
      .notNull()
      .defaultNow(),
  },
  (t) => [check("instance_license_singleton_ck", sql`${t.singleton}`)],
);

/**
 * Highest `iat` ever accepted per license: an older cert of the same license is refused even after
 * another license was stored in between.
 */
export const licenseIatSeen = licensing.table("license_iat_seen", {
  licenseId: text("license_id").primaryKey(),
  maxIat: bigint("max_iat", { mode: "number" }).notNull(),
});

/**
 * The cert of one organization (per-organization licence), as pushed by the license server. Tenant table: RLS on
 * `org_id` (see the migration), read and written through `withTenant`.
 */
export const orgLicense = licensing.table("org_license", {
  orgId: text("org_id")
    .primaryKey()
    .references(() => organization.id, { onDelete: "cascade" }),
  certRaw: text("cert_raw").notNull(),
  licenseId: text("license_id").notNull(),
  /** `iat` of the stored cert (epoch seconds). */
  iat: bigint("iat", { mode: "number" }).notNull(),
  updatedAt: timestamp("updated_at", { withTimezone: true })
    .notNull()
    .defaultNow(),
});
