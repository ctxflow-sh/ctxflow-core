import { readFileSync } from "node:fs";
import { gunzipSync } from "node:zlib";
import type postgres from "postgres";
import { inject } from "vitest";
import { startBuiltServer, type RunningServer } from "../support/server.ts";
import type { Page } from "../../shared/agent-read";
import type { OmissionKind } from "../../shared/omissions";
import { AUTH_SECRET, seedTenant, type Tenant } from "./seed.ts";
import type {
  AnalyticsOmissionPageBody as OmissionPage,
  AnalyticsConversationSummaryBody,
} from "../../app/src/generated/api/types.gen";

export type { RunningServer };

/** Starts the Go server as the app role against the integration database. */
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

/** The background jobs that a test can run on demand. */
export type SweepTask =
  "text:sweep" | "purge:sweep" | "ledger:sweep" | "auth:sweep";

/**
 * Runs the job `name` now (test-build route `/api/_test/tasks/:name`), until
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

/**
 * Waits until the background `purge:sweep` kicked by a delete has finished (nothing running, nothing
 * queued), through the test-build route `POST /api/_test/purge/idle`.
 */
export async function waitPurgeIdle(
  server: Pick<RunningServer, "baseUrl">,
): Promise<void> {
  const res = await fetch(`${server.baseUrl}/api/_test/purge/idle`, {
    method: "POST",
    headers: { origin: server.baseUrl },
  });
  if (!res.ok) throw new Error(`purge idle -> ${res.status}`);
}

/** A time window that covers the data of every test: the `from` and `to` query parameters the read API requires. */
export const WINDOW = "from=1970-01-01T00:00:00Z&to=2100-01-01T00:00:00Z";

/**
 * Like {@link WINDOW}, but ending 60 days from now: the per-day series of Health covers the last 90
 * days of the window, so data received now and fixture runs dated early 2027 both fall in it.
 */
export const RECENT_WINDOW = `from=1970-01-01T00:00:00Z&to=${new Date(Date.now() + 60 * 86_400_000).toISOString().slice(0, 10)}T00:00:00Z`;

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
 * Omission counts of an environment (`base` is `/api/v1/environments/<id>`) per conversation key and
 * kind, from the omissions list of the read API (first 100 conversations).
 */
export async function omissionsByConversation(
  server: Pick<RunningServer, "baseUrl">,
  cookie: string,
  base: string,
): Promise<Record<string, Partial<Record<OmissionKind, number>>>> {
  const keyOf = new Map(
    (
      await getJson<Page<AnalyticsConversationSummaryBody>>(
        server,
        cookie,
        `${base}/conversations?${WINDOW}&limit=100`,
      )
    ).items.map((c) => [c.ref, c.key]),
  );
  const perConversation: Record<
    string,
    Partial<Record<OmissionKind, number>>
  > = {};
  let cursor: string | null = null;
  do {
    const page: OmissionPage = await getJson<OmissionPage>(
      server,
      cookie,
      `${base}/omissions?${WINDOW}&limit=100${cursor === null ? "" : `&cursor=${encodeURIComponent(cursor)}`}`,
    );
    for (const o of page.items) {
      const key = keyOf.get(o.conversationRef ?? "");
      if (key === undefined) throw new Error("omission without conversation");
      const kinds = (perConversation[key] ??= {});
      kinds[o.kind] = (kinds[o.kind] ?? 0) + 1;
    }
    cursor = page.nextCursor;
  } while (cursor !== null);
  return perConversation;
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
  new URL(`../fixtures/agent-traces/${file}`, import.meta.url);

/** Requests of a gzip fixture of `tests/fixtures/agent-traces`. */
function fixtureRequests(file: string): unknown[] {
  return JSON.parse(
    gunzipSync(readFileSync(fixtureUrl(file))).toString("utf8"),
  ) as unknown[];
}

/** Seeds an environment and posts every request of an agent-traces fixture. */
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

/** End of the latest span of the agent-traces fixtures (2026-11-18T18:26:49Z): the anchor of {@link shiftFixtureToNow}. */
const AGENT_TRACES_END_MS = Date.UTC(2026, 10, 18, 18, 27);

/**
 * A `transform` for {@link IngestOptions} that moves every `*UnixNano` time of an agent-traces fixture request so that the
 * fixture ends now. Specs that open a page on its default window (the last 30 days) need it: a fixed date ages out.
 */
export function shiftFixtureToNow(body: unknown): void {
  const offsetNs = BigInt(Date.now() - AGENT_TRACES_END_MS) * 1_000_000n;
  const shift = (node: unknown): void => {
    if (Array.isArray(node)) node.forEach(shift);
    else if (typeof node === "object" && node !== null) {
      for (const [key, value] of Object.entries(node)) {
        if (key.endsWith("UnixNano") && typeof value === "string") {
          Reflect.set(node, key, String(BigInt(value) + offsetNs));
        } else shift(value);
      }
    }
  };
  shift(body);
}

/** Options of {@link ingestFixture}. */
export interface IngestOptions {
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
  for (const body of fixtureRequests(`${name}.otlp.json.gz`)) {
    options.transform?.(body);
    const res = await postTraces(server, tenant.secret, body);
    if (res.status !== 200) {
      throw new Error(`POST /v1/traces -> ${res.status}`);
    }
  }
}
