import {
  healthSchema,
  projectRegistrationSchema,
  projectStateSchema,
  type Health,
  type ProjectRegistration,
  type ProjectState,
} from "#shared/demo-agent/protocol";
import type { z } from "zod";
import { domainError } from "../errors";
import { log } from "../log";
import type { DemoAgentConfig } from "./demo-agent.config";

/** Longest a call to the demo agent service may take. */
const TIMEOUT_MS = 2_000;

/** Calls `{url}{path}` with the shared secret and parses the answer with `schema`; any failure is UNAVAILABLE. */
async function call<S extends z.ZodType>(
  config: DemoAgentConfig,
  path: string,
  schema: S,
  init: { method: "GET" | "PUT"; body?: unknown } = { method: "GET" },
): Promise<z.infer<S>> {
  let res: Response;
  try {
    res = await fetch(`${config.url}${path}`, {
      method: init.method,
      headers: {
        authorization: `Bearer ${config.secret}`,
        ...(init.body === undefined
          ? {}
          : { "content-type": "application/json" }),
      },
      body: init.body === undefined ? undefined : JSON.stringify(init.body),
      signal: AbortSignal.timeout(TIMEOUT_MS),
      redirect: "error",
    });
  } catch (error) {
    log.error("demo-agent.unreachable", { path }, error);
    throw domainError("UNAVAILABLE", "The demo agent is not reachable");
  }
  if (!res.ok) {
    log.warn("demo-agent.refused", { path, status: res.status });
    throw domainError("UNAVAILABLE", "The demo agent refused the request");
  }
  const parsed = schema.safeParse(await res.json().catch(() => null));
  if (!parsed.success) {
    log.warn("demo-agent.bad_response", { path });
    throw domainError("UNAVAILABLE", "The demo agent answered badly");
  }
  return parsed.data;
}

/** `GET /v1/health`. */
export function getHealth(config: DemoAgentConfig): Promise<Health> {
  return call(config, "/v1/health", healthSchema);
}

/** `GET /v1/projects/{projectId}`: whether the service has a key for the project. */
export function getProjectState(
  config: DemoAgentConfig,
  projectId: string,
): Promise<ProjectState> {
  return call(
    config,
    `/v1/projects/${encodeURIComponent(projectId)}`,
    projectStateSchema,
  );
}

/** `PUT /v1/projects/{projectId}`: registers the project and its ingest key. */
export function registerProject(
  config: DemoAgentConfig,
  projectId: string,
  registration: ProjectRegistration,
): Promise<ProjectState> {
  return call(
    config,
    `/v1/projects/${encodeURIComponent(projectId)}`,
    projectStateSchema,
    { method: "PUT", body: projectRegistrationSchema.parse(registration) },
  );
}
