import { implement } from "@orpc/server";
import type { ImplementerInternalWithMiddlewares } from "@orpc/server";
import type { H3Event } from "h3";
import { contract } from "#shared/contract";
import { domainErrors } from "./infra/domain-errors";

/** What every procedure gets from the mount (`server/api/v1/[...].ts`): the request, as the h3 helpers read it. */
export interface BaseContext {
  event: H3Event;
}

/**
 * The implementer of the contract: `os.<domain>.<procedure>.use(...).handler(...)`. Handlers are
 * checked against the contract (input, output, declared errors); `errors.CODE(...)` is the only
 * way to fail on purpose. `domainErrors` maps a `DomainError` thrown by a service to the declared one.
 */
export const os: ImplementerInternalWithMiddlewares<
  typeof contract,
  BaseContext,
  BaseContext
> = implement(contract, {
  // `Infinity` makes the auth middlewares run before input validation; never call `.$config()` on
  // builders derived from `os` (oRPC would compute Infinity - Infinity = NaN).
  // Validate the input after the auth middlewares (oRPC clamps it to the chain length): a caller
  // without a session gets 401 and never a 400 for the shape of a request it may not make.
  initialInputValidationIndex: Number.POSITIVE_INFINITY,
})
  .$context<BaseContext>()
  .use(domainErrors);
