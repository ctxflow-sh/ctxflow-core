import { isError } from "h3";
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

/**
 * Runs an existing helper that fails with h3 `createError` (`requirePermission`, `getEntitlements`,
 * `withEnvironment`, ...) and turns its refusal into the matching error the procedure declared.
 * A refusal the procedure did not declare is rethrown as it is: it ends as a 500 and is logged, so a
 * missing `.errors()` entry shows up in the first test instead of as a wrong status in production.
 * It exists so the helpers that the h3 routes still use are not copied; when the last route is gone
 * the helpers can throw the declared errors themselves and this file goes away.
 */
export async function viaH3<T>(
  errors: BridgeErrors,
  run: () => Promise<T>,
): Promise<T> {
  try {
    return await run();
  } catch (error) {
    if (!isError(error)) throw error;
    const message = error.statusMessage || undefined;
    const code = dataCode(error.data);
    const gate = gateErrorSchema.safeParse(error.data);
    if (gate.success && gate.data.code === "feature_not_licensed") {
      if (errors.LICENSE_REQUIRED) {
        throw errors.LICENSE_REQUIRED({
          message,
          data: { feature: gate.data.feature },
        });
      }
    } else if (gate.success && gate.data.code === "limit_reached") {
      if (errors.LIMIT_EXCEEDED) {
        throw errors.LIMIT_EXCEEDED({
          message,
          data: { limit: gate.data.limit, max: gate.data.max },
        });
      }
    } else if (
      error.statusCode === 409 &&
      code === NO_ACTIVE_ORGANIZATION &&
      errors.NO_ACTIVE_ORGANIZATION
    ) {
      throw errors.NO_ACTIVE_ORGANIZATION({ message });
    } else if (error.statusCode === 401 && errors.UNAUTHORIZED) {
      throw errors.UNAUTHORIZED({ message });
    } else if (error.statusCode === 403 && errors.FORBIDDEN) {
      throw errors.FORBIDDEN({ message });
    } else if (error.statusCode === 404 && errors.NOT_FOUND) {
      throw errors.NOT_FOUND({ message });
    } else if (error.statusCode === 409 && errors.CONFLICT) {
      throw errors.CONFLICT({ message });
    }
    throw error;
  }
}
