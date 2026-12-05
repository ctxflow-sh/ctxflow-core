import type { LicenseCallFailure } from "#shared/license";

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
  no_org_license: 404,
};

/** The HTTP error of a failed activation or renewal: a stable `data.reason` and a status the UI can switch on. */
export function licenseCallError(reason: LicenseCallFailure) {
  return createError({
    statusCode: STATUS_BY_FAILURE[reason],
    statusMessage: "License request failed",
    data: { reason },
  });
}
