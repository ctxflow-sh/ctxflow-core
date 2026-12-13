import { implement } from "@orpc/server";
import type { H3Event } from "h3";
import { contract } from "#shared/contract";

/** What every procedure gets from the mount (`server/api/[...].ts`): the request, as the h3 helpers read it. */
export interface BaseContext {
  event: H3Event;
}

/**
 * The implementer of the contract: `os.<domain>.<procedure>.use(...).handler(...)`. Handlers are
 * checked against the contract (input, output, declared errors); `errors.CODE(...)` is the only
 * way to fail on purpose.
 */
export const os = implement(contract).$context<BaseContext>();
