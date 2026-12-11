import { existsSync, readFileSync } from "node:fs";
import { gunzipSync } from "node:zlib";
import type postgres from "postgres";
import { inject } from "vitest";
import { startBuiltServer, type RunningServer } from "../support/server.ts";
import { AUTH_SECRET, seedTenant, type Tenant } from "./seed.ts";

export type { RunningServer };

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

/** The scheduled tasks of `nitro.scheduledTasks` that a test can run on demand. */
export type SweepTask = "text:sweep" | "purge:sweep" | "ledger:sweep";

/**
 * Runs the scheduled task `name` now (test-build route, `server/test-build/run-task-route.ts`), until
 * `done` holds: a sweep works in bounded steps, so one run may leave work for the next. Fails after
 * `maxRuns` runs, so a sweep that never gets there fails the test instead of looping.
 */
export async function runTaskUntil(
  server: Pick<RunningServer, "baseUrl">,
  name: SweepTask,
  done: () => Promise<boolean>,
  maxRuns = 10,
): Promise<void> {
  for (let run = 1; run <= maxRuns; run++) {
    const res = await fetch(
      `${server.baseUrl}/api/_test/tasks/${encodeURIComponent(name)}`,
      { method: "POST", headers: { origin: server.baseUrl } },
    );
    if (!res.ok) throw new Error(`task ${name} -> ${res.status}`);
    if (await done()) return;
  }
  throw new Error(`${name} did not finish in ${maxRuns} runs`);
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

/**
 * Sends a JSON body to an API route as the signed-in user whose session `cookie` is given, with
 * the `Origin` the CSRF middleware expects, and returns the raw response.
 */
export function sendJson(
  server: Pick<RunningServer, "baseUrl">,
  cookie: string,
  method: "POST" | "PUT" | "PATCH" | "DELETE",
  path: string,
  body: unknown,
): Promise<Response> {
  return fetch(`${server.baseUrl}${path}`, {
    method,
    headers: {
      cookie,
      origin: server.baseUrl,
      "content-type": "application/json",
    },
    body: JSON.stringify(body),
  });
}

/** GETs a route as the signed-in user whose session `cookie` is given and returns the raw response. */
export function getRaw(
  server: Pick<RunningServer, "baseUrl">,
  cookie: string,
  path: string,
): Promise<Response> {
  return fetch(`${server.baseUrl}${path}`, { headers: { cookie } });
}

const fixtureUrl = (file: string): URL =>
  new URL(`../fixtures/spike/${file}`, import.meta.url);

/** Requests of a gzip fixture of `tests/fixtures/spike`. */
function fixtureRequests(file: string): unknown[] {
  return JSON.parse(
    gunzipSync(readFileSync(fixtureUrl(file))).toString("utf8"),
  ) as unknown[];
}

type SpanList = { name: string }[];

/**
 * Renames the `ingest.*` spans of an OTLP/JSON request in place, so the ledger keeps them (the
 * span counts of the parity) but the normalizer no longer reads them as the pipeline's events.
 */
function hideIngestSpans(body: unknown): void {
  if (typeof body !== "object" || body === null) return;
  const request = body as {
    resourceSpans?: { scopeSpans?: { spans?: SpanList }[] }[];
  };
  for (const rs of request.resourceSpans ?? []) {
    for (const ss of rs.scopeSpans ?? []) {
      for (const sp of ss.spans ?? []) {
        if (sp.name.startsWith("ingest.")) sp.name = `legacy-${sp.name}`;
      }
    }
  }
}

/**
 * Seeds an environment, posts every request of a spike fixture (the span projection runs in the request). With
 * `observe`, it also posts the observer events of the spike (`<name>.observe.otlp.json.gz`: the
 * `index.change` and `source.version` spans, M12 T8).
 */
export async function ingestFixture(
  admin: postgres.Sql,
  server: Pick<RunningServer, "baseUrl">,
  name: string,
  options: IngestOptions = {},
): Promise<Tenant> {
  const tenant = await seedTenant(admin, name.replace("_", "-"));
  await ingestFixtureInto(admin, server, tenant, name, options);
  return tenant;
}

/** Options of {@link ingestFixture}. */
export interface IngestOptions {
  observe?: boolean;
  pipeline?: boolean;
  /** Changes each request body in place before it is posted. */
  transform?: (body: unknown) => void;
}

/** Posts the fixture `name` with the key of an existing tenant (or environment) */
export async function ingestFixtureInto(
  admin: postgres.Sql,
  server: Pick<RunningServer, "baseUrl">,
  tenant: Tenant,
  name: string,
  options: IngestOptions = {},
): Promise<void> {
  const files = [`${name}.otlp.json.gz`];
  const observe = `${name}.observe.otlp.json.gz`;
  // A database without observer events (the SQL-API spike has none) has no such file.
  if (options.observe === true && existsSync(fixtureUrl(observe))) {
    files.push(observe);
  }
  for (const file of files) {
    for (const body of fixtureRequests(file)) {
      // Unless `pipeline` is set, the scenario is an environment whose ingestion is not
      // instrumented. The `ingest.*` spans of the spike would be the pipeline's own view of the
      // same index and, as pipeline events win over the observer's (ADR-013), they would replace
      // the observer figures under test. They stay in the ledger, renamed.
      if (options.pipeline !== true) hideIngestSpans(body);
      options.transform?.(body);
      const res = await postTraces(server, tenant.secret, body);
      if (res.status !== 200) {
        throw new Error(`POST /v1/traces -> ${res.status}`);
      }
    }
  }
}
