import type { CertRejection, LicenseCallFailure } from "#shared/license";

const STATUS_BY_FAILURE: Record<LicenseCallFailure, number> = {
  invalid_credential: 400,
  max_instances: 409,
  license_cancelled: 410,
  unreachable: 502,
  bad_grant: 502,
  older_cert: 409,
  busy: 409,
  lease_lost: 409,
  not_activated: 409,
  not_found: 404,
};

/** The HTTP error of a failed activation or renewal: a stable `data.reason` and a status the UI can switch on. */
export function licenseCallError(reason: LicenseCallFailure) {
  return createError({
    statusCode: STATUS_BY_FAILURE[reason],
    statusMessage: "License request failed",
    data: { reason },
  });
}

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
