/**
 * Contract of the license: the state of the license of the instance, how an instance admin
 * activates, pastes or renews a cert, and how the owner of an organization refreshes its cert
 * (org-scoped certificate). Failures of a call to the license server carry a stable `data.reason`.
 */
import { z } from "zod";
import {
  activateBodySchema,
  licenseStatusResponseSchema,
  licenseStatusSchema,
  pasteCertBodySchema,
} from "../license";
import {
  errors,
  instanceAdminErrors,
  sessionErrors,
  tenantErrors,
} from "./errors";
import { noInput, route } from "./conventions";

/** The refusals of an instance admin request that calls the license server or installs a cert. */
const licenseCallErrors = {
  ...instanceAdminErrors,
  VALIDATION: errors.VALIDATION,
  LICENSE_REJECTED: errors.LICENSE_REJECTED,
  LICENSE_CONFLICT: errors.LICENSE_CONFLICT,
  LICENSE_CANCELLED: errors.LICENSE_CANCELLED,
  LICENSE_SERVER_UNREACHABLE: errors.LICENSE_SERVER_UNREACHABLE,
} as const;

/**
 * The refusals of the refresh of an org cert (owner of the active organization): the license call
 * ones, the 404 of an instance without a license source and the 404 of a license server that has
 * no license for the organization.
 */
const refreshErrors = {
  ...licenseCallErrors,
  ...tenantErrors,
  NOT_FOUND: errors.NOT_FOUND,
  LICENSE_NOT_FOUND: errors.LICENSE_NOT_FOUND,
} as const;

export const licenseContract = {
  status: {
    get: route({
      method: "GET",
      path: "/license",
      operationId: "getLicenseStatus",
      tags: ["License"],
      summary: "License status of the instance",
      description:
        "State, plan, features, `exp`, `sub_end`, the last renewal and the clock skew, plus `canManage` (whether the caller is an instance admin). Non-admins get the reduced shape. An admin looking at an instance that never stored a license creates its id.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(noInput)
      .output(licenseStatusResponseSchema)
      .errors(sessionErrors),
  },
  activate: {
    create: route({
      method: "POST",
      path: "/license/activate",
      operationId: "activateLicense",
      tags: ["License"],
      summary:
        "Activate the instance with a license key or an activation token",
      description:
        "Instance admin only. Both go through the same call to the license server. 409 `replace_required` when the instance already holds a license and `replace` is not `true`. 400 `invalid_credential`, 409 `max_instances`, 410 `license_cancelled`, 502 `unreachable`.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(activateBodySchema)
      .output(licenseStatusSchema)
      .errors(licenseCallErrors),
  },
  cert: {
    create: route({
      method: "POST",
      path: "/license/cert",
      operationId: "pasteLicenseCert",
      tags: ["License"],
      summary: "Store a pasted cert",
      description:
        "Instance admin only. For air-gapped instances or the cert of our own deployment. 400 with the rejection code when it does not verify; 409 `older_cert` when the license already had a newer one.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(pasteCertBodySchema)
      .output(licenseStatusSchema)
      .errors(licenseCallErrors),
  },
  renew: {
    create: route({
      method: "POST",
      path: "/license/renew",
      operationId: "renewLicense",
      tags: ["License"],
      summary: "Renew the cert now",
      description:
        "Instance admin only. Renews the cert at the license server and stores it. Errors as in activate; 409 `not_activated` when the instance has no renewal token. A failure keeps the stored cert.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(noInput)
      .output(licenseStatusSchema)
      .errors(licenseCallErrors),
  },
  orgCert: {
    refresh: route({
      method: "POST",
      path: "/license/org-cert/refresh",
      operationId: "refreshOrgCert",
      tags: ["License"],
      summary:
        "Ask the license server for the current cert of the active organization",
      description:
        "Owner of the active organization only. The cert is verified and stored as for a push, and must name this organization. 404 when the instance has no license source: nothing is written and the license server is not called.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(noInput)
      .output(z.object({ orgId: z.string() }))
      .errors(refreshErrors),
  },
};
