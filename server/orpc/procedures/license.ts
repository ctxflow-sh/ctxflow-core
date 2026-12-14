import { licenseStatusReducedSchema } from "#shared/license";
import { getEntitlements } from "../../http/get-entitlements";
import { getLicenseStatus } from "../../license/cache";
import {
  activateInstance,
  initializeInstance,
  installInstanceCert,
  refreshOrgCert,
  renewInstance,
} from "../../license/license.service";
import { isInstanceAdmin } from "../../http/require-instance-admin";
import { os } from "../base";
import { viaH3 } from "../h3-bridge";
import { instanceAdmin, permission, session } from "../middleware";

export const licenseRouter = {
  status: {
    get: os.license.status.get.use(session()).handler(async ({ context }) => {
      const { user } = context.auth;
      let status = await getLicenseStatus();
      if (isInstanceAdmin(user)) {
        // An instance that never stored a license has no id yet: an admin looking at the page creates it.
        if (status.instanceId === "") status = await initializeInstance();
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
      .use(instanceAdmin())
      .handler(({ input }) =>
        activateInstance(
          "key" in input
            ? { key: input.key }
            : { activation_token: input.activation_token },
        ),
      ),
  },
  cert: {
    create: os.license.cert.create
      .use(instanceAdmin())
      .handler(({ input }) => installInstanceCert(input.cert)),
  },
  renew: {
    create: os.license.renew.create
      .use(instanceAdmin())
      .handler(() => renewInstance()),
  },
  orgCert: {
    refresh: os.license.orgCert.refresh
      // Owner only (the admin role cannot delete the organization).
      .use(permission({ organization: ["delete"] }))
      .handler(async ({ context, errors }) => {
        const entitlements = await viaH3(errors, () =>
          getEntitlements(context.event),
        );
        // Without a license source the route does not exist: nothing is written, the license server is not called.
        return refreshOrgCert(
          context.tenant.tenantId,
          entitlements.license !== null,
        );
      }),
  },
};
