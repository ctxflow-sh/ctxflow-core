/**
 * The one error of the domain layers (services, repos, rules). It is keyed by a code of the error
 * catalogue (`shared/contract/errors.ts`) and knows nothing about HTTP: the status comes from the
 * catalogue and the transport maps the error once (oRPC middleware, `toEnvelope`).
 */
import type { z } from "zod";
import type { errors } from "#shared/contract/errors";

/** Every code of the catalogue. */
export type ErrorCode = keyof typeof errors;

type Catalogue = typeof errors;

/** The typed `data` of the codes that carry one (the catalogue entry's zod schema). */
type DataOf<C extends ErrorCode> = Catalogue[C] extends {
  data: infer S extends z.ZodType;
}
  ? z.infer<S>
  : never;

/** The trailing arguments of `new DomainError(code, message, ...)`: `data` is required exactly when the code has a schema. */
export type DataArgs<C extends ErrorCode> = [DataOf<C>] extends [never]
  ? []
  : [data: DataOf<C>];

/** A refusal of a use case or a query, identified by a catalogue code. */
export class DomainError<C extends ErrorCode = ErrorCode> extends Error {
  readonly code: C;
  readonly data: DataOf<C> | undefined;

  constructor(code: C, message: string | undefined, ...data: DataArgs<C>) {
    super(message);
    this.name = "DomainError";
    this.code = code;
    // `data` is `[]` or `[DataOf<C>]`; the rest element has no wider type to read it from.
    this.data = data[0];
  }
}

/** Generic factory: `domainError("LIMIT_EXCEEDED", undefined, { code: "limit_reached", limit, max })`. */
export function domainError<C extends ErrorCode>(
  code: C,
  message?: string,
  ...data: DataArgs<C>
): DomainError<C> {
  return new DomainError(code, message, ...data);
}

/** The thing does not exist, or exists in another tenant. */
export const notFound = (message?: string): DomainError<"NOT_FOUND"> =>
  new DomainError("NOT_FOUND", message);

/** The request clashes with the current state (a name in use, a stale version). */
export const conflict = (message?: string): DomainError<"CONFLICT"> =>
  new DomainError("CONFLICT", message);

/** A caller that may not do this. */
export const forbidden = (message?: string): DomainError<"FORBIDDEN"> =>
  new DomainError("FORBIDDEN", message);

/** No valid session. */
export const unauthorized = (message?: string): DomainError<"UNAUTHORIZED"> =>
  new DomainError("UNAUTHORIZED", message);

/** The input is well typed but invalid for the domain; `issues` name the fields. */
export function validation(
  issues: DataOf<"VALIDATION">["issues"],
  message?: string,
): DomainError<"VALIDATION"> {
  return new DomainError("VALIDATION", message, { issues });
}

/** A count limit of the plan is reached. */
export function limitExceeded(
  data: Pick<DataOf<"LIMIT_EXCEEDED">, "limit" | "max">,
  message?: string,
): DomainError<"LIMIT_EXCEEDED"> {
  return new DomainError("LIMIT_EXCEEDED", message, {
    code: "limit_reached",
    ...data,
  });
}

/** A password sign-up that the instance does not allow. */
export const signupClosed = (): DomainError<"SIGNUP_CLOSED"> =>
  new DomainError("SIGNUP_CLOSED", undefined, { code: "signup_closed" });

/** The first-admin setup was asked with an email that the instance admin list does not have. */
export const notInstanceAdmin = (): DomainError<"NOT_INSTANCE_ADMIN"> =>
  new DomainError("NOT_INSTANCE_ADMIN", undefined, {
    code: "not_instance_admin",
  });

/** The first-admin setup was asked on an instance that already has a user. */
export const alreadySetUp = (): DomainError<"ALREADY_SET_UP"> =>
  new DomainError("ALREADY_SET_UP", undefined, { code: "already_set_up" });
