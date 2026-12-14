import { isStatementTimeout } from "../trace";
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
