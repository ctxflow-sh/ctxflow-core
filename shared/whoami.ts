/**
 * Contract of `GET /v1/whoami`: what an integrator can learn with only an API key. One definition
 * for the server (which parses its answer with it) and for the docs. The Python SDK
 * (`ctxflow-otel check`) validates the same shape by hand.
 *
 * `environment.kind` (`development | staging | production | other`, from the environment slug) lets
 * a client warn when a key is not for production. Added after the first release: a client must
 * treat a missing or unknown `kind` as "unknown", not as an error.
 */
import { z } from "zod";
import { ENVIRONMENT_KINDS } from "./environment-status";

/** Response of `GET /v1/whoami`: the key's project and environment and when data last arrived. */
export const whoamiResponseSchema = z.object({
  project: z.object({ name: z.string() }),
  environment: z.object({ name: z.string(), kind: z.enum(ENVIRONMENT_KINDS) }),
  /** ISO 8601 time of the newest event ingested for the environment; null before the first. */
  lastEventAt: z.string().nullable(),
});
export type WhoamiResponse = z.infer<typeof whoamiResponseSchema>;
