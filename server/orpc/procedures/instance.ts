import { getRequestURL } from "h3";
import { instanceHasNoUsers } from "../../auth/auth.service";
import { getDemoAgentStatus } from "../../demo-agent/demo-agent.service";
import { enabledAuthProviders } from "../../http/auth";
import { activeFeatures } from "../../entitlements/catalog";
import { entitlementsFor } from "../../entitlements/resolve";
import { getEntitlements } from "../../http/get-entitlements";
import { pingDb } from "../../instance/instance.repo";
import { pendingRebuildChains } from "../../trace/trace.repo";
import { licenseSourceConfigured } from "../../license/cache";
import { dailyUsed, hardCapOf, monthSpans } from "../../limits";
import { log } from "../../log";
import { isWorkers } from "../../utils/request-scope";
import { checkIngest, ingestStaleHours } from "../../utils/ingest-health";
import { SEMCONV_VERSION } from "../../semconv";
import { legalLinks } from "../../utils/legal";
import {
  nextUtcDayStart,
  nextUtcMonthStart,
  utcMonthStart,
} from "#shared/limits";
import { os } from "../base";
import { hasInstanceAdmins } from "../../http/require-instance-admin";
import { instanceAdmin, permission } from "../middleware";

export const instanceRouter = {
  health: {
    get: os.instance.health.get.handler(async ({ errors }) => {
      try {
        await pingDb();
      } catch {
        throw errors.DEGRADED({
          data: {
            status: "degraded",
            db: "unreachable",
            semconv: SEMCONV_VERSION,
          },
        });
      }
      return { status: "ok", db: "ok", semconv: SEMCONV_VERSION } as const;
    }),
    ingest: os.instance.health.ingest.handler(async ({ context, errors }) => {
      let health;
      try {
        health = await checkIngest(ingestStaleHours());
      } catch (error) {
        log.error(
          "health: ingest check failed",
          { route: getRequestURL(context.event).pathname },
          error,
        );
        throw errors.UNAVAILABLE();
      }
      if (health.stale) throw errors.INGEST_STALE({ data: health });
      return health;
    }),
  },
  legal: {
    get: os.instance.legal.get.handler(() => legalLinks()),
  },
  authProviders: {
    get: os.instance.authProviders.get.handler(async () => {
      const providers = enabledAuthProviders();
      return {
        ...providers,
        setupOpen: providers.password && (await instanceHasNoUsers()),
        setupAdminConfigured: hasInstanceAdmins(),
      };
    }),
  },
  rebuild: {
    get: os.instance.rebuild.get.use(instanceAdmin()).handler(async () => {
      const status = await pendingRebuildChains();
      // Pending work with no loop alive (it ended before an older instance appended): start it
      // again. Not awaited, never fails the request; a no-op on Workers and in `manual` mode.
      if (status.pending > 0 && !isWorkers()) {
        void import("../../trace/rebuild-background").then(
          ({ kickRebuild }) => kickRebuild(),
          () => undefined,
        );
      }
      return status;
    }),
  },
  demoAgent: {
    get: os.instance.demoAgent.get.handler(() => getDemoAgentStatus()),
  },
  usage: {
    get: os.instance.usage.get
      .use(permission({ project: ["read"] }))
      .handler(async ({ context }) => {
        const { tenantId } = context.tenant;
        const now = new Date();
        const { limits } = await entitlementsFor(tenantId);
        return {
          month: utcMonthStart(now).toISOString().slice(0, 7),
          spans: await monthSpans(tenantId, now),
          quota: limits["spans.per_month"] ?? null,
          hardCap: hardCapOf(limits),
          resetsAt: nextUtcMonthStart(now).toISOString(),
          exports: {
            used: await dailyUsed(tenantId, "export.per_day", now),
            limit: limits["export.per_day"] ?? null,
            resetsAt: nextUtcDayStart(now).toISOString(),
          },
        };
      }),
  },
  entitlements: {
    get: os.instance.entitlements.get.handler(async ({ context }) => {
      const ent = await getEntitlements(context.event);
      const labels = new Map(activeFeatures().map((f) => [f.name, f.label]));
      return {
        plan: ent.plan,
        features: ent.features.map((name) => ({
          name,
          label: labels.get(name) ?? name,
        })),
        limits: { ...ent.limits },
        license: ent.license,
        licenseSource: await licenseSourceConfigured(ent.license !== null),
      };
    }),
  },
};
