/**
 * Contract of the instance: what the running deployment says about itself, before and outside any
 * organization. Health probes, the legal links and sign-in methods of the login screen, and what
 * the active organization may use (usage and entitlements).
 */
import { z } from "zod";
import { entitlementsResponseSchema } from "../entitlements";
import { usageSchema } from "../limits";
import { ingestHealthSchema } from "../instance-health";
import { errors, tenantErrors } from "./errors";
import { noInput, route } from "./conventions";

/** Terms and privacy links of the login screen (`CTXFLOW_LEGAL_*`). `privacyUrl` is empty when not configured. */
const legalLinksSchema = z.object({
  termsUrl: z.string(),
  privacyUrl: z.string(),
  termsVersion: z.string(),
});

/** Which optional sign-in methods are configured. */
const authProvidersSchema = z.object({
  google: z.boolean(),
  github: z.boolean(),
});

export type LegalLinks = z.infer<typeof legalLinksSchema>;
export type AuthProviders = z.infer<typeof authProvidersSchema>;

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
      .meta({ status: "done" })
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
      .meta({ status: "done" })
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
      .meta({ status: "done" })
      .input(noInput)
      .output(legalLinksSchema.nullable()),
  },
  authProviders: {
    get: route({
      method: "GET",
      path: "/auth-providers",
      operationId: "getAuthProviders",
      tags: ["Instance"],
      summary: "Optional sign-in methods that are configured",
    })
      .meta({ status: "done" })
      .input(noInput)
      .output(authProvidersSchema),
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
      .meta({ status: "done" })
      .input(noInput)
      .output(usageSchema)
      .errors(tenantErrors),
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
      .meta({ status: "done" })
      .input(noInput)
      .output(entitlementsResponseSchema)
      .errors(tenantErrors),
  },
};
