/**
 * Contract of `GET /v1/whoami`: what an integrator can learn with only an API key. One definition
 * for the server (which parses its answer with it) and for the docs. The Python SDK
 * (`ctxflow-otel check`) validates the same shape by hand.
 */
import { z } from "zod";

/** Response of `GET /v1/whoami`: the key's project and environment and when data last arrived. */
export const whoamiResponseSchema = z.object({
  project: z.object({ name: z.string() }),
  environment: z.object({ name: z.string() }),
  /** ISO 8601 time of the newest event ingested for the environment; null before the first. */
  lastEventAt: z.string().nullable(),
});
export type WhoamiResponse = z.infer<typeof whoamiResponseSchema>;
