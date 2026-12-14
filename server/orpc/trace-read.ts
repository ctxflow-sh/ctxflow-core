import type { SpansQuery, TracesQuery } from "#shared/trace-read";
import { isStatementTimeout } from "../trace/trace.rules";
import { readTracePageOf } from "../trace/trace.service";
import type { TenantContext } from "../utils/tenant-context";

/** The constructor of a declared error without data (`errors.UNAVAILABLE`). */
export type Raise = (options?: { message?: string }) => Error;

/** The errors a bounded trace read needs: UNAVAILABLE, the declared form of a statement timeout. */
export interface TraceReadErrors {
  UNAVAILABLE: Raise;
}

/**
 * A bounded trace read: a statement that ran past its time limit becomes the declared
 * UNAVAILABLE (the client narrows the filters).
 */
export async function viaTraceRead<T>(
  errors: TraceReadErrors,
  run: () => Promise<T>,
): Promise<T> {
  try {
    return await run();
  } catch (error) {
    if (isStatementTimeout(error))
      throw errors.UNAVAILABLE({
        message: "Trace query timed out; narrow the filters",
      });
    throw error;
  }
}

/** `readTracePageOf` through `viaTraceRead`: a page of spans or traces of an environment. */
export function viaTracePage<
  Q extends SpansQuery | TracesQuery,
  T extends object,
>(
  errors: TraceReadErrors,
  tenant: TenantContext,
  environmentId: string,
  query: Q,
  type: "span" | "trace",
  list: Parameters<typeof readTracePageOf<Q, T>>[4],
): ReturnType<typeof readTracePageOf<Q, T>> {
  return viaTraceRead(errors, () =>
    readTracePageOf(tenant, environmentId, query, type, list),
  );
}
