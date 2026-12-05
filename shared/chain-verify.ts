/**
 * Contract of `GET /api/environments/:environmentId/chain/verify`: the result of verifying the
 * evidence chain of an environment (hashes, links, resources and scopes, head), from the floor
 * a retention cut stored (ADR-021) to the head.
 */
import { z } from "zod";

export const chainVerifyResponseSchema = z.object({
  ok: z.boolean(),
  /** Events checked: those after the floor up to the head. */
  checked: z.number().int().nonnegative(),
  /** `seq` of the floor a retention cut stored; absent for a chain never cut. */
  floor: z.number().int().nonnegative().optional(),
  /** The first failure: what and at which `seq`; absent when `ok`. */
  error: z.object({ seq: z.number().int(), reason: z.string() }).optional(),
});
export type ChainVerifyResponse = z.infer<typeof chainVerifyResponseSchema>;
