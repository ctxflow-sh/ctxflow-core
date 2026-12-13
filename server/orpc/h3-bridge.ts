import { isError } from "h3";
import type { H3Error } from "h3";
import type { z } from "zod";
import { gateErrorSchema } from "#shared/entitlements";

/** The constructor of a declared error without data (`errors.NOT_FOUND`). */
type Raise = (options?: { message?: string }) => Error;
/** The constructor of a declared error that carries typed data. */
type RaiseWith<D> = (options: { message?: string; data: D }) => Error;

/** The declared errors an h3 error can become; a procedure passes its own `errors`, which may hold more. */
export interface BridgeErrors {
  UNAUTHORIZED?: Raise;
  FORBIDDEN?: Raise;
  NO_ACTIVE_ORGANIZATION?: Raise;
  NOT_FOUND?: Raise;
  CONFLICT?: Raise;
  LICENSE_REQUIRED?: RaiseWith<{ feature: string }>;
  LIMIT_EXCEEDED?: RaiseWith<{ limit: string; max: number }>;
}

/** What the h3 helpers put in `data.code` of the 409 of a session without an active organization. */
const NO_ACTIVE_ORGANIZATION = "no_active_organization";

function dataCode(data: unknown): unknown {
  return typeof data === "object" && data !== null && "code" in data
    ? data.code
    : undefined;
}

/** The declared error for a refusal of the entitlement gates (`feature_not_licensed`, `limit_reached`), if the procedure declares it. */
function gateError(
  errors: BridgeErrors,
  gate: z.infer<typeof gateErrorSchema>,
  message: string | undefined,
): Error | undefined {
  return gate.code === "feature_not_licensed"
    ? errors.LICENSE_REQUIRED?.({ message, data: { feature: gate.feature } })
    : errors.LIMIT_EXCEEDED?.({
        message,
        data: { limit: gate.limit, max: gate.max },
      });
}

/** The error the procedure declared for an h3 error, or undefined when it declared none for it. */
function declaredFor(errors: BridgeErrors, error: H3Error): Error | undefined {
  const message = error.statusMessage || undefined;
  const gate = gateErrorSchema.safeParse(error.data);
  if (gate.success) return gateError(errors, gate.data, message);
  switch (error.statusCode) {
    case 401:
      return errors.UNAUTHORIZED?.({ message });
    case 403:
      return errors.FORBIDDEN?.({ message });
    case 404:
      return errors.NOT_FOUND?.({ message });
    case 409:
      return dataCode(error.data) === NO_ACTIVE_ORGANIZATION
        ? errors.NO_ACTIVE_ORGANIZATION?.({ message })
        : errors.CONFLICT?.({ message });
    default:
      return undefined;
  }
}

/**
 * Runs a helper that fails with h3 `createError` (`requirePermission`, `getEntitlements`, ...) and
 * turns its refusal into the error the procedure declared. An undeclared refusal is rethrown: it
 * ends as a logged 500, so a missing `.errors()` entry shows in the first test. It exists so the
 * helpers the h3 routes still use are not copied; it goes away with the last h3 route.
 */
export async function viaH3<T>(
  errors: BridgeErrors,
  run: () => Promise<T>,
): Promise<T> {
  try {
    return await run();
  } catch (error) {
    throw (isError(error) ? declaredFor(errors, error) : undefined) ?? error;
  }
}
