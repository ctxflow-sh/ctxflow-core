/**
 * Contract of the demo agent in the active organization: create its sample project and open an
 * embed session for the `/demo` page. The status of the demo is in `instance.ts`.
 */
import { z } from "zod";
import { errors, tenantErrors } from "./errors";
import { idSchema, isoDateTime, noInput, route } from "./conventions";
import { projectSchema } from "./projects";

const tags = ["Demo agent"] as const;

export const demoAgentContract = {
  create: route({
    method: "POST",
    path: "/demo-agent/project",
    operationId: "createDemoAgentProject",
    tags,
    summary: "Create the demo agent project with sample data",
    description:
      "Creates the `demo-agent` project with its default environments and loads sample spans into Development. 404 `NOT_FOUND` when the demo agent is not configured; 409 `CONFLICT` when the project exists; 409 `LIMIT_EXCEEDED` at `projects.max`.",
  })
    .meta({ status: "done", audience: "internal" })
    .input(noInput)
    .output(
      z.object({
        project: projectSchema,
        /** The Development environment that holds the sample data. */
        environmentId: idSchema,
        sampleSpans: z.number().int().nonnegative(),
      }),
    )
    .errors({
      ...tenantErrors,
      VALIDATION: errors.VALIDATION,
      NOT_FOUND: errors.NOT_FOUND,
      CONFLICT: errors.CONFLICT,
      LIMIT_EXCEEDED: errors.LIMIT_EXCEEDED,
    }),
  session: route({
    method: "POST",
    path: "/demo-agent/session",
    operationId: "openDemoAgentSession",
    tags,
    summary: "Open an embed session of the demo agent",
    description:
      "Returns the URL of the iframe, with a short token. 404 `NOT_FOUND` when the demo agent is off, cannot chat or the project does not exist; 503 `UNAVAILABLE` when the service cannot be reached.",
  })
    .meta({ status: "done", audience: "internal" })
    .input(noInput)
    .output(
      z.object({
        projectId: idSchema,
        environmentId: idSchema,
        embedUrl: z.url(),
        /** The short token of `embedUrl`, for the refresh messages. */
        token: z.string().min(1),
        /** Origin of the service: the one to check on `postMessage`. */
        origin: z.url(),
        expiresAt: isoDateTime,
        /** The service holds a usable read key of the project: the agent can read its data through the MCP. */
        projectData: z.boolean(),
      }),
    )
    .errors({
      ...tenantErrors,
      VALIDATION: errors.VALIDATION,
      NOT_FOUND: errors.NOT_FOUND,
      UNAVAILABLE: errors.UNAVAILABLE,
    }),
};
