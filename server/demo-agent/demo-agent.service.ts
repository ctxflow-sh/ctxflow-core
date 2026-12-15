import { randomUUID } from "node:crypto";
import {
  EMBED_TOKEN_MAX_SECONDS,
  signEmbedToken,
} from "#shared/demo-agent/protocol";
import { DEMO_PROJECT_SLUG } from "#shared/demo-agent-project";
import { createApiKey } from "../api-keys/api-keys.service";
import * as environmentRepo from "../environments/environments.repo";
import { notFound } from "../errors";
import * as projectRepo from "../projects/projects.repo";
import type { ProjectRow } from "../projects/projects.repo";
import { createProject } from "../projects/projects.service";
import type { TenantContext } from "../utils/tenant-context";
import { withTenant } from "../utils/tenant";
import {
  getHealth,
  getProjectState,
  registerProject,
} from "./demo-agent.client";
import { demoAgentConfig } from "./demo-agent.config";
import { loadSampleData } from "./sample";

/** Slug and name of the demo project, and the slug of its environment that receives the traces. */
const DEMO_PROJECT = DEMO_PROJECT_SLUG;
const DEMO_ENVIRONMENT_SLUG = "dev";
/** How long the answer of the service health is kept. */
const HEALTH_TTL_MS = 60_000;

let healthCache: { url: string; at: number; chat: boolean } | undefined;

/** Whether the demo is configured, and whether the service can chat (its health, cached for a minute). */
export async function getDemoAgentStatus(): Promise<{
  enabled: boolean;
  chat: boolean;
}> {
  const config = demoAgentConfig();
  if (config === null) return { enabled: false, chat: false };
  const now = Date.now();
  if (healthCache?.url === config.url && now - healthCache.at < HEALTH_TTL_MS) {
    return { enabled: true, chat: healthCache.chat };
  }
  const chat = await getHealth(config)
    .then((health) => health.chat)
    .catch(() => false);
  healthCache = { url: config.url, at: now, chat };
  return { enabled: true, chat };
}

/** Creates the `demo-agent` project (CONFLICT when it exists) and loads its sample data into Development. */
export async function createDemoProject(ctx: TenantContext): Promise<{
  project: ProjectRow;
  environmentId: string;
  sampleSpans: number;
}> {
  if (demoAgentConfig() === null) throw notFound("The demo agent is not on");
  const project = await createProject(ctx, DEMO_PROJECT);
  const environmentId = await withTenant(
    ctx,
    (uow) =>
      environmentRepo.findLiveIdBySlug(
        uow,
        { tenantId: ctx.tenantId, projectId: project.id },
        DEMO_ENVIRONMENT_SLUG,
      ),
    { projectId: project.id },
  );
  if (environmentId === undefined) throw notFound("Environment not found");
  const { spans } = await loadSampleData(
    { tenantId: ctx.tenantId, projectId: project.id, environmentId },
    new Date(),
  );
  return { project, environmentId, sampleSpans: spans };
}

/**
 * Opens an embed session of the demo project for `userId`: makes sure the service holds an ingest key
 * of the Development environment (creating and registering one when it has none; the core cannot read
 * a key again) and signs a short token for the iframe.
 */
export async function openDemoSession(
  ctx: TenantContext,
  userId: string,
): Promise<{
  projectId: string;
  environmentId: string;
  embedUrl: string;
  token: string;
  origin: string;
  expiresAt: string;
}> {
  const config = demoAgentConfig();
  if (config === null) throw notFound("The demo agent is not on");
  if (!(await getDemoAgentStatus()).chat) {
    throw notFound("The demo agent cannot chat");
  }
  const found = await withTenant(ctx, async (uow) => {
    const project = await projectRepo.findLiveBySlug(
      uow,
      ctx.tenantId,
      DEMO_PROJECT,
    );
    if (project === undefined) return undefined;
    const environmentId = await environmentRepo.findLiveIdBySlug(
      uow,
      { tenantId: ctx.tenantId, projectId: project.id },
      DEMO_ENVIRONMENT_SLUG,
    );
    return environmentId === undefined
      ? undefined
      : { projectId: project.id, environmentId };
  });
  if (found === undefined) throw notFound("Demo project not found");
  const { projectId, environmentId } = found;

  const state = await getProjectState(config, projectId);
  if (state.needsKey) {
    const { secret } = await createApiKey(ctx, {
      projectId,
      environmentId,
      name: DEMO_PROJECT,
    });
    await registerProject(config, projectId, {
      tenantId: ctx.tenantId,
      environmentId,
      ingestKey: secret,
      otlpEndpoint: config.otlpEndpoint,
    });
  }

  const iat = Math.floor(Date.now() / 1000);
  const exp = iat + EMBED_TOKEN_MAX_SECONDS;
  const token = await signEmbedToken(
    {
      v: 1,
      iss: "ctxflow-core",
      aud: config.origin,
      sub: userId,
      tid: ctx.tenantId,
      pid: projectId,
      eid: environmentId,
      iat,
      exp,
      jti: randomUUID(),
    },
    config.secret,
  );
  return {
    projectId,
    environmentId,
    embedUrl: `${config.url}/embed?t=${encodeURIComponent(token)}`,
    token,
    origin: config.origin,
    expiresAt: new Date(exp * 1000).toISOString(),
  };
}
