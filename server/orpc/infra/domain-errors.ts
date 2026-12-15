import { isDefinedError } from "@orpc/server";
import type { ErrorMapItem, Schema } from "@orpc/contract";
import type { Middleware, ORPCErrorConstructorMap } from "@orpc/server";
import type { ProcedureMeta } from "#shared/contract/conventions";
import { DomainError } from "../../errors";
import type { BaseContext } from "../base";

/** Any code, with or without data: what the middleware may raise, declared or not. */
type AnyCode = Record<string, ErrorMapItem<Schema<unknown, unknown>>>;

/** A middleware that may raise any error of the catalogue: which ones leave is decided per procedure, at run time. */
type AnyDeclared = Middleware<
  BaseContext,
  Record<never, never>,
  unknown,
  unknown,
  ORPCErrorConstructorMap<AnyCode>,
  ProcedureMeta
>;

/**
 * Applied to every procedure (`server/orpc/base.ts`). The one place where a `DomainError` becomes
 * the error the procedure declared: `errors[code]` is `defined` only when the contract lists the
 * code. A code the procedure did not declare is rethrown as it is, so it ends as a logged bug and a
 * 500 (see `clientInterceptors` in `./handler.ts`), like any other unexpected failure.
 */
export const domainErrors: AnyDeclared = async ({ next, errors }) => {
  try {
    return await next();
  } catch (error) {
    if (!(error instanceof DomainError)) throw error;
    // The index type allows `undefined`, but oRPC builds a constructor for every code.
    const mapped = errors[error.code]?.({
      message: error.message === "" ? undefined : error.message,
      data: error.data,
    });
    throw isDefinedError(mapped) ? mapped : error;
  }
};
