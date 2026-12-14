import { createError } from "h3";
import type { CertRejection } from "#shared/license";

/** The HTTP error of an org cert that was refused: 409 when it is older than what is stored, else 400, with the code in `data.reason`. */
export function certRejectedError(
  reason: CertRejection | "older_cert" | "unknown_org" | "not_initialized",
) {
  return createError({
    statusCode: reason === "older_cert" ? 409 : 400,
    statusMessage: "Certificate rejected",
    data: { reason },
  });
}
