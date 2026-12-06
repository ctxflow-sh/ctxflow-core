import { z } from "zod";

/** Params of the end-user routes of a project. */
export const endUserParamsSchema = z.object({ projectId: z.string().min(1) });

/**
 * Body of the search, the erase and the cancel routes: the `user.id` (or `enduser.id`) as the
 * application sends it. Compared as is, never trimmed or lower-cased.
 */
export const endUserBodySchema = z.object({
  userId: z.string().min(1).max(1024),
});

/** What exists for the user in one environment. */
const endUserCountsSchema = z.object({
  environment: z.string(),
  traces: z.number().int().nonnegative(),
  spans: z.number().int().nonnegative(),
  conversations: z.number().int().nonnegative(),
  turns: z.number().int().nonnegative(),
});

/** An erasure inside its grace period: hidden now, erased for good at `eraseAt` (ISO time). */
const pendingErasureSchema = z.object({
  userId: z.string(),
  eraseAt: z.iso.datetime(),
});

/** Response of `POST /api/projects/:projectId/end-users/search`. */
export const endUserSearchResultSchema = z.object({
  userId: z.string(),
  /** One row per environment with data of the user; empty when nothing was found. */
  rows: z.array(endUserCountsSchema),
  /** The pending erasure of this user, if any (its rows count what is hidden, not what is shown). */
  pending: pendingErasureSchema.nullable(),
});
export type EndUserSearchResult = z.infer<typeof endUserSearchResultSchema>;

/** Response of `.../end-users/erase` and `.../end-users/erase/cancel`. */
export const endUserErasureResultSchema = z.object({
  userId: z.string(),
  status: z.enum(["pending", "cancelled"]),
  /** Environments whose data was hidden (erase) or brought back (cancel). */
  environments: z.number().int().nonnegative(),
  /** ISO time of the physical erase; null once cancelled. */
  eraseAt: z.iso.datetime().nullable(),
});
export type EndUserErasureResult = z.infer<typeof endUserErasureResultSchema>;

/** One pending erasure of the project's list. */
const pendingErasureItemSchema = z.object({
  userId: z.string(),
  /** Name (or email, when the name is empty) of the member who requested it; null when that member no longer exists. */
  requestedBy: z.string().nullable(),
  /** ISO time of the request. */
  requestedAt: z.iso.datetime(),
  /** ISO time of the physical erase. */
  eraseAt: z.iso.datetime(),
});
export type PendingErasureItem = z.infer<typeof pendingErasureItemSchema>;

/** Response of `GET /api/projects/:projectId/end-users/erasures`: the pending erasures, oldest first. */
export const pendingErasureListSchema = z.object({
  erasures: z.array(pendingErasureItemSchema),
});
export type PendingErasureList = z.infer<typeof pendingErasureListSchema>;
