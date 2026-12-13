import { licenseStatusReducedSchema } from "#shared/license";
import type { CertRejection, LicenseCallFailure } from "#shared/license";
import { getEntitlements } from "../../entitlements/resolve";
import {
  dropLicenseCache,
  getLicenseStatus,
  licenseSourceConfigured,
} from "../../license/cache";
import { requestOrgCert } from "../../license/client";
import { withLease } from "../../license/lease";
import { activateLicense, renewLicense } from "../../license/lifecycle";
import { installOrgCert } from "../../license/org-cert";
import { installCert, nowSeconds, touchInstance } from "../../license/service";
import { isInstanceAdmin } from "../../utils/require-instance-admin";
import { os } from "../base";
import { viaH3 } from "../h3-bridge";
import { permission, session } from "../middleware";

type Rejection =
  LicenseCallFailure | CertRejection | "unknown_org" | "not_initialized";

/** A constructor of a declared error that carries the stable `reason`. */
type RaiseReason = (options: {
  message?: string;
  data: { reason: string };
}) => Error;

/** The error constructors of the license failures (declared by every procedure that can raise them). */
interface LicenseErrors {
  LICENSE_REJECTED: RaiseReason;
  LICENSE_CONFLICT: RaiseReason;
  LICENSE_CANCELLED: RaiseReason;
  LICENSE_SERVER_UNREACHABLE: RaiseReason;
  NOT_FOUND: (options?: { message?: string }) => Error;
}

/**
 * The declared error of a failed call to the license server or a refused cert: the status of each
 * reason as before, with the stable `data.reason` that the UI switches on. `message` is the old
 * status message ("License request failed" for a call, "Certificate rejected" for a cert).
 */
function failure(errors: LicenseErrors, reason: Rejection, message?: string) {
  const options = { message, data: { reason } };
  switch (reason) {
    case "unreachable":
    case "bad_grant":
      return errors.LICENSE_SERVER_UNREACHABLE(options);
    case "license_cancelled":
      return errors.LICENSE_CANCELLED(options);
    case "max_instances":
    case "older_cert":
    case "busy":
    case "lease_lost":
    case "not_activated":
      return errors.LICENSE_CONFLICT(options);
    case "not_found":
      return errors.NOT_FOUND({ message });
    default:
      return errors.LICENSE_REJECTED(options);
  }
}

/** 403 unless the user is an instance admin (`CTXFLOW_INSTANCE_ADMINS`); the session middleware already gave the 401. */
function assertInstanceAdmin(
  user: Parameters<typeof isInstanceAdmin>[0],
  forbidden: () => Error,
): void {
  if (!isInstanceAdmin(user)) throw forbidden();
}

const CALL_FAILED = "License request failed";
const CERT_REJECTED = "Certificate rejected";

export const licenseRouter = {
  status: {
    get: os.license.status.get.use(session()).handler(async ({ context }) => {
      const { user } = context.auth;
      let status = await getLicenseStatus();
      if (isInstanceAdmin(user)) {
        // An instance that never stored a license has no id yet: an admin looking at the page creates it.
        if (status.instanceId === "") {
          await touchInstance(useDb(), nowSeconds());
          dropLicenseCache();
          status = await getLicenseStatus();
        }
        return { ...status, canManage: true as const };
      }
      return {
        ...licenseStatusReducedSchema.parse(status),
        canManage: false as const,
      };
    }),
  },
  activate: {
    create: os.license.activate.create
      .use(session())
      .handler(async ({ context, input, errors }) => {
        assertInstanceAdmin(context.auth.user, () => errors.FORBIDDEN());
        const result = await activateLicense(
          useDb(),
          "key" in input
            ? { key: input.key }
            : { activation_token: input.activation_token },
        );
        if (!result.ok) throw failure(errors, result.reason, CALL_FAILED);
        return result.status;
      }),
  },
  cert: {
    create: os.license.cert.create
      .use(session())
      .handler(async ({ context, input, errors }) => {
        assertInstanceAdmin(context.auth.user, () => errors.FORBIDDEN());
        const db = useDb();
        await touchInstance(db, nowSeconds());
        // Under the lease, so a cert cannot land between a renewal's call and its write.
        const run = await withLease(db, () => installCert(db, input.cert));
        if (!run.held) throw failure(errors, "busy", CALL_FAILED);
        const result = run.value;
        dropLicenseCache();
        if (!result.ok) throw failure(errors, result.reason, CERT_REJECTED);
        return result.status;
      }),
  },
  renew: {
    create: os.license.renew.create
      .use(session())
      .handler(async ({ context, errors }) => {
        assertInstanceAdmin(context.auth.user, () => errors.FORBIDDEN());
        const result = await renewLicense(useDb(), { force: true });
        if (!result.ok) throw failure(errors, result.reason, CALL_FAILED);
        return result.status;
      }),
  },
  orgCert: {
    refresh: os.license.orgCert.refresh
      // Owner only (the admin role cannot delete the organization).
      .use(permission({ organization: ["delete"] }))
      .handler(async ({ context, errors }) => {
        const { tenantId } = context.tenant;
        const entitlements = await viaH3(errors, () =>
          getEntitlements(context.event),
        );
        // Without a license source the route does not exist: nothing is written, the license server is not called.
        if (!(await licenseSourceConfigured(entitlements.license !== null))) {
          throw errors.NOT_FOUND();
        }
        const db = useDb();
        const { id } = await touchInstance(db, nowSeconds());
        const call = await requestOrgCert(id, tenantId);
        if (!call.ok) throw failure(errors, call.reason, CALL_FAILED);
        const result = await installOrgCert(db, call.cert, tenantId);
        if (!result.ok) throw failure(errors, result.reason, CERT_REJECTED);
        return { orgId: result.orgId };
      }),
  },
};
