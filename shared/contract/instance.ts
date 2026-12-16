/**
 * Contract of the instance: what the running deployment says about itself, before and outside any
 * organization. Health probes, the legal links and sign-in methods of the login screen, and what
 * the active organization may use (usage and entitlements).
 */
import { z } from "zod";
import { entitlementsResponseSchema } from "../entitlements";
import { usageSchema } from "../limits";
import { ingestHealthSchema } from "../instance-health";
import {
  authProvidersSchema,
  legalLinksSchema,
  rebuildStatusSchema,
} from "../instance";
import { errors, instanceAdminErrors, keyErrors, tenantErrors } from "./errors";
import { noInput, route } from "./conventions";

export const instanceContract = {
  health: {
    get: route({
      method: "GET",
      path: "/health",
      operationId: "getHealth",
      tags: ["Health"],
      summary: "Liveness and database reachability",
      description:
        "200 while the process and the database answer; 503 with the health report when the database is unreachable. Use it for the container healthcheck.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "instance",
        mcp: { expose: false },
      })
      .input(noInput)
      .output(
        z.object({
          status: z.literal("ok"),
          db: z.literal("ok"),
          semconv: z.string(),
        }),
      )
      .errors({ DEGRADED: errors.DEGRADED }),
    ingest: route({
      method: "GET",
      path: "/health/ingest",
      operationId: "getIngestHealth",
      tags: ["Health"],
      summary: "Ingest staleness for an uptime monitor",
      description:
        "With `CTXFLOW_INGEST_STALE_HOURS` unset the check is off and the answer is 200 `off`. Otherwise 200 while the newest ingested event is newer than the threshold (or nothing was ingested yet), 503 when it is older or the database cannot be read.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "instance",
        mcp: { expose: false },
      })
      .input(noInput)
      .output(ingestHealthSchema)
      .errors({
        INGEST_STALE: errors.INGEST_STALE,
        UNAVAILABLE: errors.UNAVAILABLE,
      }),
  },
  legal: {
    get: route({
      method: "GET",
      path: "/legal",
      operationId: "getLegalLinks",
      tags: ["Instance"],
      summary: "Terms and privacy links",
      description: "`null` when no terms acceptance is required.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(noInput)
      .output(legalLinksSchema.nullable()),
  },
  authProviders: {
    get: route({
      method: "GET",
      path: "/auth-providers",
      operationId: "getAuthProviders",
      tags: ["Instance"],
      summary:
        "Sign-in methods that are enabled and whether mail is configured",
    })
      .meta({ status: "done", audience: "internal" })
      .input(noInput)
      .output(authProvidersSchema),
  },
  rebuild: {
    get: route({
      method: "GET",
      path: "/rebuild",
      operationId: "getRebuildStatus",
      tags: ["Instance"],
      summary: "Chains still waiting to be rebuilt after an upgrade",
      description:
        "Instance admins only. `pending` counts the chains whose projection is older than the running version, up to a cap; `capped` is true when more wait. Zero when nothing is being rebuilt.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(noInput)
      .output(rebuildStatusSchema)
      .errors(instanceAdminErrors),
  },
  demoAgent: {
    get: route({
      method: "GET",
      path: "/demo-agent",
      operationId: "getDemoAgentStatus",
      tags: ["Instance"],
      summary: "Whether the demo agent is on and can chat",
      description:
        "`enabled` when the instance is configured with a demo agent service; `chat` when that service answers and has its AI keys.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(noInput)
      .output(z.object({ enabled: z.boolean(), chat: z.boolean() })),
  },
  usage: {
    get: route({
      method: "GET",
      path: "/usage",
      operationId: "getUsage",
      tags: ["Usage"],
      summary: "Span usage of the active organization this month",
      description:
        "Counted against its effective limits (license first, then configuration). Any member may read it.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "organization",
        mcp: { expose: true },
      })
      .input(noInput)
      .output(usageSchema)
      .errors(keyErrors),
  },
  entitlements: {
    get: route({
      method: "GET",
      path: "/entitlements",
      operationId: "getEntitlements",
      tags: ["Entitlements"],
      summary: "What the active organization may use",
      description:
        "Plan, the paid features that are on, the limits and the cert they come from. A limit that is absent has no limit.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(noInput)
      .output(entitlementsResponseSchema)
      .errors(tenantErrors),
  },
};
