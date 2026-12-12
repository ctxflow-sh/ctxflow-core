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

/** Most traces per environment that the search labels; the rest make the result partial. */
export const MAX_LABELED_TRACES = 2000;

/** Most other end users listed in `shared.users`. */
export const SHARED_USERS_SHOWN = 20;

/** Another end-user id marked in the traces of the user. */
const sharedUserSchema = z.object({
  environment: z.string(),
  userRef: z.string(),
  /** Turns that resolve to this user; 0 when no turn resolves to it (it is marked on spans only). */
  turns: z.number().int().nonnegative(),
  /** Conversation refs of those turns (the first few). */
  conversations: z.array(z.string()),
});
export type SharedUser = z.infer<typeof sharedUserSchema>;

/**
 * What else the traces of the user hold. The erasure is per trace, so all of it is erased too.
 * Empty (and `partial` false) when the traces hold nothing but the user's own data.
 */
const sharedSchema = z.object({
  /** Other end-user ids marked on any span of the traces, most turns first (at most `SHARED_USERS_SHOWN`). */
  users: z.array(sharedUserSchema),
  /** Other end users found but not listed. */
  usersMore: z.number().int().nonnegative(),
  /** Turns that resolve to no end user; they can include the user's own. */
  unresolvedTurns: z.number().int().nonnegative(),
  /** True when some traces were not checked (too many): every number here is a lower bound. */
  partial: z.boolean(),
});
export type SharedData = z.infer<typeof sharedSchema>;

/** An erasure inside its grace period: hidden now, erased for good at `eraseAt` (ISO time). */
const pendingErasureSchema = z.object({
  userId: z.string(),
  eraseAt: z.iso.datetime(),
});

/** Response of `POST /api/projects/:projectId/end-users/search`. */
export const endUserSearchResultSchema = z.object({
  userId: z.string(),
  /**
   * One row per environment with data of the user; empty when nothing was found. `traces` are the
   * traces the erasure takes; `spans`, `conversations` and `turns` are the user's own (their turns
   * and the spans of those turns). While an erasure is pending `spans`, `conversations` and `turns`
   * are 0: nothing is left to count.
   */
  rows: z.array(endUserCountsSchema),
  /** What else the traces hold (erased with them); empty while an erasure is pending. */
  shared: sharedSchema,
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
