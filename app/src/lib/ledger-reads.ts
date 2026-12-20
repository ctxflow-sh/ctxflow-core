import type { QueryFunctionContext } from "@tanstack/vue-query";
import { getLedgerEventOptions } from "@/generated/api/@tanstack/vue-query.gen";
import type { LedgerEventBody } from "@/generated/api/types.gen";
import { errorStatus } from "@/lib/errors";

/** The answer of one event read: the event, or null when the API says it cannot be read (404). */
export interface LedgerEventRead {
  seq: number;
  event: LedgerEventBody | null;
}

/**
 * The read of one event as a view read takes it: a 404 is an answer (`event: null`), not a failure,
 * so the view tells the user the event cannot be read instead of showing an error with a retry.
 */
export function readableEventQuery(environmentId: string, seq: number) {
  const options = getLedgerEventOptions({ path: { environmentId, seq } });
  return {
    queryKey: [...options.queryKey, "readable"],
    queryFn: async (ctx: QueryFunctionContext): Promise<LedgerEventRead> => {
      const read = options.queryFn;
      if (typeof read !== "function") {
        throw new Error("The event read has no query function");
      }
      try {
        const event = await read({
          client: ctx.client,
          queryKey: options.queryKey,
          meta: ctx.meta,
          signal: ctx.signal,
        });
        return { seq, event };
      } catch (error) {
        if (errorStatus(error) === 404) return { seq, event: null };
        throw error;
      }
    },
  };
}
