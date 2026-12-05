import { environmentParamsSchema } from "#shared/agent-read";
import {
  chainVerifyResponseSchema,
  type ChainVerifyResponse,
} from "#shared/chain-verify";
import { verifyChain } from "../../../../ledger";

/**
 * Verifies the evidence chain of an environment from its retention floor (ADR-021) to the head,
 * in one snapshot: gapless `seq`, `prev_hash` links, hashes, derived columns, resources and
 * scopes, head. Read-only; reads the whole remaining chain, so owners and admins only
 * (`environment:update`).
 */
export default defineEventHandler(
  async (event): Promise<ChainVerifyResponse> => {
    const ctx = await requirePermission(event, { environment: ["update"] });
    const { environmentId } = await getValidatedRouterParams(
      event,
      environmentParamsSchema.parse,
    );
    const chain = await withEnvironment(ctx, environmentId, (_tx, c) =>
      Promise.resolve(c),
    );
    const result = await verifyChain(chain);
    return chainVerifyResponseSchema.parse(
      result.ok
        ? {
            ok: true,
            checked: result.length - (result.floor ?? 0),
            ...(result.floor === null ? {} : { floor: result.floor }),
          }
        : {
            ok: false,
            checked: 0,
            error: { seq: result.seq, reason: result.reason },
          },
    );
  },
);
