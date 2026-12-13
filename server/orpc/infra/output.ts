import { Procedure, isLazy, isProcedure } from "@orpc/server";
import type { AnyRouter } from "@orpc/server";

declare const __CTXFLOW_TEST_BUILD__: boolean;

/**
 * Output validation is on in dev and test builds, so a handler that returns the wrong shape fails
 * in the first run. In production it is on too, except for procedures marked `largeRead` in the
 * contract: validating a page of thousands of rows costs as much as reading it.
 */
export function validateAllOutputs(): boolean {
  return import.meta.dev || __CTXFLOW_TEST_BUILD__;
}

/**
 * The router with the output schema removed from every `largeRead` procedure (oRPC validates what
 * a procedure's schema says and nothing when it has none). The handlers keep their contract-checked
 * types: only the router that serves requests is rewritten.
 */
export function withoutLargeReadOutput(router: AnyRouter): AnyRouter {
  if (isProcedure(router)) {
    const def = router["~orpc"];
    return def.meta.largeRead === true
      ? new Procedure({ ...def, outputSchema: undefined })
      : router;
  }
  return Object.fromEntries(
    Object.entries(router).map(([key, child]) => [
      key,
      // A lazy router is not loaded yet, so it keeps validating every output (the safe side).
      isLazy(child) ? child : withoutLargeReadOutput(child),
    ]),
  );
}
