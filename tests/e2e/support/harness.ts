import { readFileSync } from "node:fs";
import { gunzipSync } from "node:zlib";
import type postgres from "postgres";
import type { RunningServer } from "./server.ts";
import { seedTenant, type Tenant } from "./seed.ts";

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
 * A time window that covers the data of every test, from the epoch to 60 days from now: the `from` and `to` query
 * parameters the read API requires.
 */
export const WINDOW = `from=${new Date(0).toISOString()}&to=${new Date(Date.now() + 60 * 24 * 60 * 60 * 1000).toISOString()}`;

const fixtureUrl = (file: string): URL =>
  new URL(`../../fixtures/agent-traces/${file}`, import.meta.url);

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

/** 10:00 UTC, forty days ago: the origin of the spans a spec writes by hand. Computed once per process. */
const SPAN_ORIGIN_MS =
  new Date().setUTCHours(10, 0, 0, 0) - 40 * 24 * 60 * 60 * 1000;

/** `ms` after the origin of the hand-written spans, in nanoseconds since the epoch, as OTLP sends them. */
export function spanNanos(ms: number): string {
  return String(
    BigInt(SPAN_ORIGIN_MS) * 1_000_000n + BigInt(Math.round(ms * 1_000_000)),
  );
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
