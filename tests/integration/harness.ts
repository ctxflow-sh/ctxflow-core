import { readFileSync } from "node:fs";
import { gunzipSync } from "node:zlib";
import type postgres from "postgres";
import { inject } from "vitest";
import { startBuiltServer, type RunningServer } from "../support/server.ts";
import { AUTH_SECRET, seedTenant, type Tenant } from "./seed.ts";

export type { RunningServer };

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

/** Starts the built server (`.output`) as the app role against the integration database. */
export function startServer(
  extraEnv: Readonly<Record<string, string>> = {},
): Promise<RunningServer> {
  return startBuiltServer(inject("appUrl"), AUTH_SECRET, extraEnv);
}

/** POSTs an OTLP/JSON body to `/v1/traces` with the key of `secret` (none when undefined). */
export function postTraces(
  server: Pick<RunningServer, "baseUrl">,
  secret: string | undefined,
  body: unknown,
): Promise<Response> {
  return fetch(`${server.baseUrl}/v1/traces`, {
    method: "POST",
    headers: {
      "content-type": "application/json",
      ...(secret === undefined ? {} : { authorization: `Bearer ${secret}` }),
    },
    body: JSON.stringify(body),
  });
}

/**
 * Waits, polling until `timeoutMs`, for the normalizer cursor of the environment to reach the head
 * of its ledger (the run is a background job of the server, not part of the response).
 */
export async function waitNormalized(
  admin: postgres.Sql,
  tenant: Tenant,
  timeoutMs = 90_000,
): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const [row] = await admin<{ head: string | null; cursor: string | null }[]>`
      select
        (select max(seq) from evidence_event where tenant_id = ${tenant.tenantId}
          and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId})::text as head,
        (select last_seq from normalize_cursor where tenant_id = ${tenant.tenantId}
          and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId})::text as cursor`;
    if (row?.head != null && row.head === row.cursor) return;
    if (Date.now() > deadline) {
      throw new Error(
        `normalizer did not reach the ledger head: head=${row?.head} cursor=${row?.cursor}`,
      );
    }
    await sleep(250);
  }
}

/** GETs a JSON API route as the signed-in user whose session `cookie` is given (see `seedSession`). */
export async function getJson<T>(
  server: Pick<RunningServer, "baseUrl">,
  cookie: string,
  path: string,
): Promise<T> {
  const res = await fetch(`${server.baseUrl}${path}`, {
    headers: { cookie },
  });
  if (!res.ok) throw new Error(`GET ${path} -> ${res.status}`);
  return (await res.json()) as T;
}

/** GETs a route as the signed-in user whose session `cookie` is given and returns the raw response. */
export function getRaw(
  server: Pick<RunningServer, "baseUrl">,
  cookie: string,
  path: string,
): Promise<Response> {
  return fetch(`${server.baseUrl}${path}`, { headers: { cookie } });
}

/** Seeds an environment, posts every request of a spike fixture and waits for the normalizer. */
export async function ingestFixture(
  admin: postgres.Sql,
  server: Pick<RunningServer, "baseUrl">,
  name: string,
): Promise<Tenant> {
  const tenant = await seedTenant(admin, name.replace("_", "-"));
  const file = new URL(
    `../fixtures/spike/${name}.otlp.json.gz`,
    import.meta.url,
  );
  const requests = JSON.parse(
    gunzipSync(readFileSync(file)).toString("utf8"),
  ) as unknown[];
  for (const body of requests) {
    const res = await postTraces(server, tenant.secret, body);
    if (res.status !== 200) {
      throw new Error(`POST /v1/traces -> ${res.status}`);
    }
  }
  await waitNormalized(admin, tenant);
  return tenant;
}
