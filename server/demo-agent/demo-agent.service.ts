import { randomUUID } from "node:crypto";
import {
  EMBED_TOKEN_MAX_SECONDS,
  signEmbedToken,
  type ProjectState,
} from "#shared/demo-agent/protocol";
import { createApiKey, deleteApiKey } from "../api-keys/api-keys.service";
import { toServiceKeySummary } from "../credentials/credentials.rules";
import {
  createServiceKey,
  deleteServiceKey,
  listServiceKeys,
  revokeServiceKey,
  type CreatedCredential,
  type CredentialRow,
  type KeyIssuer,
} from "../credentials/credentials.service";
import * as environmentRepo from "../environments/environments.repo";
import { DomainError, domainError, notFound } from "../errors";
import { log } from "../log";
import * as projectRepo from "../projects/projects.repo";
import { NAME_TAKEN_MESSAGE, type ProjectRow } from "../projects/projects.repo";
import { createProject } from "../projects/projects.service";
import type { TenantContext } from "../utils/tenant-context";
import { withTenant } from "../utils/tenant";
import {
  getHealth,
  getProjectState,
  registerProject,
} from "./demo-agent.client";
import { demoAgentConfig, type DemoAgentConfig } from "./demo-agent.config";
import { loadSampleData } from "./sample";

/** Name of the demo project (its slug follows), and the slug of its environment that receives the traces. */
const DEMO_PROJECT = "demo-agent";
const DEMO_ENVIRONMENT_SLUG = "dev";
/** Name of the read keys the core mints for the service, to find the previous one and revoke it. */
const READ_KEY_NAME = "demo-agent-read";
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

/** How many names (`demo-agent`, `demo-agent-2`, …) are tried before giving up. */
const DEMO_NAME_TRIES = 20;

/** Inserts the demo project under the first free name: the demo is found by its kind, so the name is free. */
async function createDemoProjectRow(ctx: TenantContext): Promise<ProjectRow> {
  for (let attempt = 1; attempt < DEMO_NAME_TRIES; attempt++) {
    const name = attempt === 1 ? DEMO_PROJECT : `${DEMO_PROJECT}-${attempt}`;
    try {
      return await createProject(ctx, name, "demo");
    } catch (error) {
      const nameTaken =
        error instanceof DomainError &&
        error.code === "CONFLICT" &&
        error.message === NAME_TAKEN_MESSAGE;
      if (!nameTaken) throw error;
    }
  }
  return createProject(ctx, `${DEMO_PROJECT}-${DEMO_NAME_TRIES}`, "demo");
}

/** Creates the demo project (kind `demo`) (CONFLICT when it exists) and loads its sample data into Development. */
export async function createDemoProject(ctx: TenantContext): Promise<{
  project: ProjectRow;
  environmentId: string;
  sampleSpans: number;
}> {
  if (demoAgentConfig() === null) throw notFound("The demo agent is not on");
  const project = await createDemoProjectRow(ctx);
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

/** The expiry of a service key; every one has it (the policy forbids a key that never expires). */
function expiryOf(row: CredentialRow): Date {
  if (row.expiresAt === null) {
    throw domainError("UNAVAILABLE", "The read key has no expiry");
  }
  return row.expiresAt;
}

/**
 * Revokes the read keys of the demo agent of `projectId` created before `before`. The service key
 * list is the record: keys are told apart by name and by the project of their metadata, so a key
 * a person made by hand with the name `demo-agent-read` in the demo project is revoked too
 * (accepted). A key with unreadable metadata is skipped, and a failed revoke is logged (the name
 * only) and never fails the session: the registration already succeeded.
 */
async function revokeOldReadKeys(
  ctx: TenantContext,
  projectId: string,
  before: Date,
): Promise<void> {
  let rows: CredentialRow[];
  try {
    rows = await listServiceKeys(ctx);
  } catch {
    log.warn("demo-agent.revoke_old_read_key_failed", { name: READ_KEY_NAME });
    return;
  }
  for (const row of rows) {
    if (row.name !== READ_KEY_NAME || row.createdAt >= before) continue;
    try {
      const key = toServiceKeySummary(row);
      if (key.projectId === projectId && key.revokedAt === null) {
        await revokeServiceKey(ctx, key.id);
      }
    } catch {
      // Unreadable metadata or a failed revoke: skip this key, the next session retries.
      log.warn("demo-agent.revoke_old_read_key_failed", {
        name: READ_KEY_NAME,
      });
    }
  }
}

/** Deletes one key minted by a session whose registration failed; a failed delete is logged and never stops the rest. */
async function discardKey(
  kind: "ingest" | "read",
  projectId: string,
  keyId: string,
  remove: () => Promise<void>,
): Promise<void> {
  try {
    await remove();
  } catch (error) {
    log.error(
      "demo-agent.discard_key_failed",
      { projectId, keyId, kind },
      error,
    );
  }
}

/**
 * Issues what the service lacks and registers it. The keys of this call were never handed out if
 * the registration fails: they are deleted (each on its own) and the error is rethrown; the previous
 * keys stay. A new read key revokes the previous one once the registration succeeded.
 */
async function provisionKeys(
  ctx: TenantContext,
  config: DemoAgentConfig,
  issuer: KeyIssuer,
  scope: { projectId: string; environmentId: string },
  state: ProjectState,
): Promise<void> {
  const { projectId, environmentId } = scope;
  const ingest = state.needsKey
    ? await createApiKey(ctx, { projectId, environmentId, name: DEMO_PROJECT })
    : undefined;
  let readKey: CreatedCredential | undefined;
  try {
    readKey = state.needsReadKey
      ? await createServiceKey(
          ctx,
          { name: READ_KEY_NAME, role: "viewer", projectId },
          issuer,
        )
      : undefined;
    await registerProject(config, projectId, {
      tenantId: ctx.tenantId,
      environmentId,
      otlpEndpoint: config.otlpEndpoint,
      ...(ingest === undefined ? {} : { ingestKey: ingest.secret }),
      ...(readKey === undefined
        ? {}
        : {
            readAccess: {
              key: readKey.secret,
              expiresAt: expiryOf(readKey.row).toISOString(),
            },
          }),
    });
  } catch (error) {
    if (ingest !== undefined) {
      await discardKey("ingest", projectId, ingest.row.id, () =>
        deleteApiKey(ctx, { projectId, environmentId, keyId: ingest.row.id }),
      );
    }
    if (readKey !== undefined) {
      const keyId = readKey.row.id;
      await discardKey("read", projectId, keyId, () =>
        deleteServiceKey(ctx, keyId),
      );
    }
    throw error;
  }
  if (readKey !== undefined) {
    await revokeOldReadKeys(ctx, projectId, readKey.row.createdAt);
  }
}

/**
 * Opens an embed session of the demo project for `userId`: makes sure the service holds an ingest key
 * of the Development environment and a read key of the project (the MCP server of this core, role
 * `viewer`, limited to the project, with the policy expiry). The core issues only what the service
 * says it lacks, because it cannot read a key again; a new read key revokes the previous one. Then
 * it signs a short token for the iframe.
 */
export async function openDemoSession(
  ctx: TenantContext,
  userId: string,
  issuer: KeyIssuer,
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
    const project = await projectRepo.findLiveDemo(uow, ctx.tenantId);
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
  if (state.needsKey || state.needsReadKey) {
    await provisionKeys(
      ctx,
      config,
      issuer,
      { projectId, environmentId },
      state,
    );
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
