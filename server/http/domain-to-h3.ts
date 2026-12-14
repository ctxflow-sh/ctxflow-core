import { createError, type H3Error } from "h3";
import type { DomainError } from "../errors";
import { toEnvelope } from "../orpc/infra/envelope";

/** The h3 error of a `DomainError`, for routes outside the `/api` envelope (`/api/auth/**`, pages). */
export function h3ErrorOf(error: DomainError): H3Error {
  const { status, message, data } = toEnvelope(error);
  return createError({ statusCode: status, statusMessage: message, data });
}
