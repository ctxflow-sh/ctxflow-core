import { z } from "zod";
import { ORG_ROLES } from "./access";

/**
 * Days a deleted organization, project or environment is kept before `purge:sweep` deletes it for
 * good. The database enforces the same value (`ctxflow_purge_grace()`, migration 0075);
 * this copy is for messages and for the date `markDeleted` returns.
 */
export const PURGE_GRACE_DAYS = 7;

/** Response of the delete routes: when the data is erased for good. */
export const deleteResultSchema = z.object({
  /** ISO 8601 time at which `purge:sweep` may start. */
  purgeAfter: z.iso.datetime(),
  graceDays: z.number().int(),
});

/** Response of `DELETE /api/organization`: also the organization the session moved to (null: none left). */
export const deleteOrganizationResultSchema = deleteResultSchema.extend({
  activeOrganizationId: z.string().nullable(),
});

/** Body of `POST /api/organization/restore` and `POST /api/organization/purge`: a deleted organization cannot be the active one. */
export const restoreOrganizationBodySchema = z.object({
  organizationId: z.string().min(1),
});

/** Response of the restore routes. */
export const restoreResultSchema = z.object({ restored: z.literal(true) });

/** Response of the purge-now routes: the purge is marked and has been started; it finishes in the background. */
export const purgeNowResultSchema = z.object({ purging: z.literal(true) });

/** An environment or a project in its grace period: a restore brings it back until `purgeAfter`. */
export const pendingDeletionSchema = z.object({
  id: z.string(),
  name: z.string(),
  /** ISO 8601 time of the delete. */
  deletedAt: z.iso.datetime(),
  /** ISO 8601 time at which `purge:sweep` may start. */
  purgeAfter: z.iso.datetime(),
  /** "Delete now" was confirmed: it can no longer be restored and is being purged. */
  purging: z.boolean(),
});

/** An organization in its grace period, as listed to its owners. */
export const pendingOrganizationSchema = z.object({
  id: z.string(),
  name: z.string(),
  /** ISO 8601 time of the delete. */
  requestedAt: z.iso.datetime(),
  /** ISO 8601 time at which `purge:sweep` may start. */
  purgeAfter: z.iso.datetime(),
  /** "Delete now" was confirmed: it can no longer be restored and is being purged. */
  purging: z.boolean(),
});

/**
 * What a delete takes with it; the response of the `delete-impact` routes. Counts come from
 * the database. `spans` is approximate: it is the number of ledger events (spans plus their
 * deduplicated resources and scopes), read from the chain heads instead of counting rows.
 */
export const deleteImpactSchema = z.object({
  /** Members that lose access, by role. Only an organization delete has it. */
  membersLosingAccess: z
    .partialRecord(z.enum(ORG_ROLES), z.number().int())
    .optional(),
  /** Pending invitations the delete cancels. Only an organization delete has it. */
  pendingInvitations: z.number().int().optional(),
  /** Contained counts; null when the scope cannot hold that kind (an environment has no projects). */
  projects: z.number().int().nullable(),
  environments: z.number().int().nullable(),
  spans: z.number().int(),
  activeApiKeys: z.number().int(),
  /** ISO 8601 time of the last accepted event; null when nothing was ever ingested. */
  lastIngestAt: z.string().nullable(),
  /** Organizations that go with the account because the user is their only member. */
  alsoDeletesOrganizations: z.array(z.string()).optional(),
});

/** Response of `GET /api/account/delete-impact`: the impact and what blocks the delete. */
export const accountDeleteImpactSchema = z.object({
  impact: deleteImpactSchema,
  /** Organizations where the user is the only owner and others are members. */
  blockedBy: z.array(
    z.object({
      id: z.string(),
      organization: z.string(),
      members: z.number().int(),
      /** The other members by role: who stays without an owner. */
      others: z.partialRecord(z.enum(ORG_ROLES), z.number().int()),
    }),
  ),
});
