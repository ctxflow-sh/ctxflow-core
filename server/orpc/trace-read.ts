import type { SpansQuery, TracesQuery } from "#shared/trace-read";
import { isStatementTimeout } from "../trace/trace.rules";
import { readTracePageOf } from "../trace/trace.service";
import type { TenantContext } from "../utils/tenant-context";
import { viaH3 } from "./h3-bridge";
import type { BridgeErrors, Raise } from "./h3-bridge";

/**
 * `viaH3` for a bounded trace read: a statement that ran past its time limit becomes the
 * declared UNAVAILABLE (the client narrows the filters).
 */
export async function viaTraceRead<T>(
  errors: BridgeErrors & { UNAVAILABLE: Raise },
  run: () => Promise<T>,
): Promise<T> {
  try {
    return await viaH3(errors, run);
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
  errors: BridgeErrors & { UNAVAILABLE: Raise },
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
