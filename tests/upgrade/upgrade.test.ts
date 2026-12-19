import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import { gunzipSync } from "node:zlib";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import {
  getJson,
  postTraces,
  omissionsByConversation,
  WINDOW,
} from "../integration/harness.ts";
import type { Page } from "../../shared/agent-read";
import type { OmissionKind } from "../../shared/omissions";
import {
  APP_PASSWORD,
  OWNER_PASSWORD,
  UpgradeStack,
  requireImage,
  type CoreContainer,
} from "./docker.ts";
import type {
  AnalyticsEnvironmentMetricsBody as EnvironmentMetrics,
  AnalyticsOmissionSummaryBody as OmissionSummary,
  AnalyticsConversationSummaryBody,
  AnalyticsTurnSummary,
} from "../../app/src/generated/api/types.gen";

/**
 * Upgrades a database WITH DATA from the previous release image to the current one, as an operator
 * does: old image (roles, migrate, serve), data through the HTTP API, old container stopped, the
 * current image migrates (`ctxflow migrate`, then serve), the projection rebuilt, then the public
 * read API, the ledger chain, the API keys and the session compared with what the old server held
 * (and the figures in `tests/fixtures/agent-traces/expected.json`).
 *
 * `CTXFLOW_UPGRADE_FROM_IMAGE`: the previous release (required). `CTXFLOW_UPGRADE_TO_IMAGE`: the
 * image under test (required). Both must be in the local Docker image store. They may be the same
 * image: a same-version upgrade keeps the data and has nothing to migrate.
 */
const FROM_IMAGE = process.env["CTXFLOW_UPGRADE_FROM_IMAGE"] ?? "";
const TO_IMAGE = process.env["CTXFLOW_UPGRADE_TO_IMAGE"];

/** A projection tag no release has: marks every chain as written by another projection version. */
const OTHER_TAG = "span-projection@upgrade-test";

/** The public URL of the app (`CTXFLOW_BASE_URL`): the containers publish on a port Docker picks, so the test sends it as `Origin`. */
const APP_URL = "http://localhost:3000";
const AUTH_SECRET = "upgrade-test-secret-0123456789abcdef0123";
const CASES = ["ctxobs", "ctxobs_sql", "ctxobs_unst"] as const;
type Case = (typeof CASES)[number];

interface Expected {
  spans: number;
  turns: number;
  tool_calls: number;
  conversations: number;
  retrieved_chunks: number;
  tool_calls_client: number;
  tool_calls_server: number;
}
type Unavailable = { unavailable: string };
interface Usage {
  metrics: Record<
    string,
    { numerator: number; denominator: number } | Unavailable
  >;
  omissions: Record<string, number | Unavailable>;
  /** Omission counts per conversation key and kind. */
  byConversation: Record<string, Partial<Record<OmissionKind, number>>>;
}

const fixture = (file: string) =>
  new URL(`../fixtures/agent-traces/${file}`, import.meta.url);
const expected = JSON.parse(readFileSync(fixture("expected.json"), "utf8")) as {
  usage: Record<Case, Usage>;
} & Record<Case, Expected>;

/** Requests of a gzip fixture of `tests/fixtures/agent-traces`. */
function fixtureRequests(name: Case): unknown[] {
  return JSON.parse(
    gunzipSync(readFileSync(fixture(`${name}.otlp.json.gz`))).toString("utf8"),
  ) as unknown[];
}

/** One environment of the old server: its id and the API key it was ingested with. */
interface Env {
  id: string;
  key: string;
}

const stack = new UpgradeStack();
let cookie = "";
let userEmail = "";
let projectId = "";
const envs = new Map<Case, Env>();
/** What the old server left, taken before the upgrade. */
let before: { counts: Record<string, number>; heads: Map<Case, string> };
let current: CoreContainer | undefined;

const appUrl = () => stack.url("ctxflow_app", APP_PASSWORD);
const ownerUrl = () => stack.url("ctxflow", OWNER_PASSWORD);

/** The environment an operator of the compose kit has (`deploy/docker-compose.yml`: `auto` mode needs the owner URL), plus open sign-up for the test user. */
const serverEnv = (): Record<string, string> => ({
  CTXFLOW_DATABASE_URL: appUrl(),
  CTXFLOW_DATABASE_MIGRATION_URL: ownerUrl(),
  CTXFLOW_AUTH_SECRET: AUTH_SECRET,
  CTXFLOW_BASE_URL: APP_URL,
  CTXFLOW_MAIL_TRANSPORT: "log",
  CTXFLOW_AUTH_METHODS: "magic-link",
  CTXFLOW_SIGNUP: "open",
});

/** Time, in ms, that a probe of the previous release may take: an image that has all it needs starts to serve. */
const PROBE_MS = 15_000;

/**
 * The environment of the previous release, which names its two auth variables differently. The image says which
 * variables it misses when it starts (some images say all of them at once, some only the first): each probe adds what
 * the last one reported, until a probe reports nothing or the bound is reached.
 */
function previousReleaseEnv(): Record<string, string> {
  const found: Record<string, string> = {};
  for (let probe = 0; probe < 6; probe++) {
    const run = stack.run(
      FROM_IMAGE,
      ["serve"],
      { ...serverEnv(), ...found, CTXFLOW_UPGRADE_MODE: "schema-manual" },
      PROBE_MS,
    );
    const missing = [...run.output.matchAll(/([A-Z][A-Z0-9_]*) must be set/g)]
      .map((m) => m[1] ?? "")
      .filter((name) => name !== "" && !(name in found));
    if (missing.length === 0) return { ...serverEnv(), ...found };
    for (const name of missing) {
      found[name] = name.endsWith("_URL") ? APP_URL : AUTH_SECRET;
    }
  }
  throw new Error("the previous release still misses variables after 6 probes");
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

beforeAll(async () => {
  if (TO_IMAGE === undefined || TO_IMAGE === "") {
    throw new Error(
      "CTXFLOW_UPGRADE_TO_IMAGE is not set: name the image to upgrade to (a local tag, built with `docker build -t ctxflow-core:local .`).",
    );
  }
  if (FROM_IMAGE === "") {
    throw new Error(
      "CTXFLOW_UPGRADE_FROM_IMAGE is not set: name the image of the previous release.",
    );
  }
  requireImage("CTXFLOW_UPGRADE_FROM_IMAGE", FROM_IMAGE);
  requireImage("CTXFLOW_UPGRADE_TO_IMAGE", TO_IMAGE);
  await stack.up();
});

afterEach((ctx) => {
  if (ctx.task.result?.state !== "fail") return;
  stack.snapshotLogs();
  for (const [name, log] of stack.logs) report(name, log);
});

afterAll(() => {
  stack.down();
});

/** Prints the log of a container on a failed run. */
function report(name: string, log: string): void {
  console.error(`\n----- log of ${name} -----\n${log.slice(-8000)}\n-----`);
}

/** The sign-in link that the log transport wrote for `email`, once it shows in the container log. */
async function loggedMagicLink(container: string, email: string) {
  for (let i = 0; i < 100; i++) {
    const line = stack
      .logOf(container)
      .split("\n")
      .find((l) => l.includes(`mail: to ${email}: Your ctxflow sign-in link`));
    const url = line === undefined ? null : /https?:\/\/[^\s"\\]+/.exec(line);
    if (url !== null) return url[0];
    await sleep(100);
  }
  throw new Error(`no sign-in link was logged for ${email}`);
}

/** Sends a JSON body to an API route with the `Origin` of the app (the server checks it against `CTXFLOW_BASE_URL`). */
function sendJson(
  server: Pick<CoreContainer, "baseUrl">,
  cookie: string,
  method: "POST",
  path: string,
  body: unknown,
): Promise<Response> {
  return fetch(`${server.baseUrl}${path}`, {
    method,
    headers: {
      ...(cookie === "" ? {} : { cookie }),
      origin: APP_URL,
      "content-type": "application/json",
    },
    body: JSON.stringify(body),
  });
}

/** Where each release takes the request of a sign-in link. */
const OLD_LINK_PATH = "/api/auth/sign-in/magic-link";
const NEW_LINK_PATH = "/api/v1/auth/sign-in/magic-link";

/** Signs a user in by email link (open sign-up) and returns the session `Cookie` header. */
async function signUp(container: CoreContainer, email: string, path: string) {
  const asked = await sendJson(container, "", "POST", path, { email });
  expect(asked.status).toBe(200);
  // The link names the public URL of the app; the container is on another port.
  const url = (await loggedMagicLink(container.name, email)).replace(
    APP_URL,
    container.baseUrl,
  );
  const link = await fetch(url, { redirect: "manual" });
  const session = link.headers
    .getSetCookie()
    .map((c) => c.split(";")[0] ?? "")
    .filter((c) => /^(?:__Secure-)?[\w.-]*session_token=/.test(c));
  expect(session).toHaveLength(1);
  return session.join("; ");
}

/** The JSON body of a 200 response; any other status fails with the body as the message. */
async function bodyOf<T>(res: Response): Promise<T> {
  const text = await res.text();
  if (res.status !== 200)
    throw new Error(`${res.url} -> ${res.status}: ${text}`);
  return JSON.parse(text) as T;
}

/** Number of migrations goose records as applied (the baseline counts as one). */
const migrationCount = (): number =>
  Number(
    stack.psql(
      "select count(*) from goose_db_version where is_applied and version_id > 0",
    ),
  );

/** Rows of the tables the old server wrote outside the ledger: they must survive the upgrade untouched. */
const TABLES = [
  '"user"',
  "session",
  "organization",
  "member",
  "project",
  "environment",
  "api_key",
] as const;

/** Row count of each table of {@link TABLES}. */
function tableCounts(): Record<string, number> {
  return Object.fromEntries(
    TABLES.map((t) => [t, Number(stack.psql(`select count(*) from ${t}`))]),
  );
}

/** Head of the ledger chain of an environment: its last `seq` and hash. */
const chainHead = (envId: string): string =>
  stack
    .psql(
      `select seq || ':' || hash from evidence_event where environment_id = '${envId}' order by seq desc limit 1`,
    )
    .trim();

/** The ledger holds the spans of the agent-traces fixtures, as the span-read integration test checks. */
function expectLedger(): void {
  for (const name of CASES) {
    const env = envs.get(name);
    if (env === undefined) throw new Error("no environment");
    expect([
      name,
      stack
        .psql(
          `select count(*) from evidence_event where environment_id = '${env.id}' and kind = 'span'`,
        )
        .trim(),
    ]).toEqual([name, String(expected[name].spans)]);
  }
}

/** Environment API path of the project created on the old server. */
const envBase = (id: string) => `/api/v1/environments/${id}`;

describe("upgrade from the previous release image to the current one", () => {
  it("starts the previous release on an empty database", async () => {
    expect(stack.bootstrapRoles(FROM_IMAGE).status).toBe(0);
    const migrate = stack.run(FROM_IMAGE, ["migrate"], {
      CTXFLOW_DATABASE_MIGRATION_URL: ownerUrl(),
    });
    expect(migrate.status, migrate.output).toBe(0);
    current = await stack.serve("old", FROM_IMAGE, previousReleaseEnv());
  });

  it("creates an organization, a project and API keys through the HTTP API", async () => {
    if (current === undefined) throw new Error("the old server is not up");
    userEmail = `upgrade-${randomUUID()}@example.test`;
    cookie = await signUp(current, userEmail, OLD_LINK_PATH);
    const org = await sendJson(
      current,
      cookie,
      "POST",
      "/api/auth/organization/create",
      {
        name: "Upgrade",
        slug: `upgrade-${randomUUID().slice(0, 8)}`,
      },
    );
    expect(org.status, await org.text()).toBe(200);
    const created = await sendJson(
      current,
      cookie,
      "POST",
      "/api/v1/projects",
      {
        name: "agent-traces",
      },
    );
    projectId = (await bodyOf<{ id: string }>(created)).id;
    const environments = await getJson<{ id: string; slug: string }[]>(
      current,
      cookie,
      `/api/v1/projects/${projectId}/environments`,
    );
    // One environment per fixture: the three default environments of a project.
    expect(environments.length).toBeGreaterThanOrEqual(CASES.length);
    for (const [i, name] of CASES.entries()) {
      const env = environments[i];
      if (env === undefined) throw new Error("missing environment");
      const key = await sendJson(
        current,
        cookie,
        "POST",
        `/api/v1/projects/${projectId}/environments/${env.id}/api-keys`,
        { name: `upgrade-${name}` },
      );
      envs.set(name, {
        id: env.id,
        key: (await bodyOf<{ secret: string }>(key)).secret,
      });
    }
  });

  it("ingests the agent-traces fixtures by OTLP/HTTP", async () => {
    if (current === undefined) throw new Error("the old server is not up");
    for (const name of CASES) {
      const env = envs.get(name);
      if (env === undefined) throw new Error("no environment");
      for (const body of fixtureRequests(name)) {
        const res = await postTraces(current, env.key, body);
        expect(res.status, `${name}: POST /v1/traces`).toBe(200);
      }
    }
  });

  it("holds every ledger span of the fixtures before the upgrade", () => {
    expectLedger();
  });

  it("records what the old server holds", () => {
    const heads = new Map<Case, string>();
    for (const [name, env] of envs) heads.set(name, chainHead(env.id));
    before = { counts: tableCounts(), heads };
    expect(before.counts["project"]).toBeGreaterThan(0);
    expect(before.counts["api_key"]).toBeGreaterThanOrEqual(CASES.length);
    expect(before.counts["session"]).toBeGreaterThan(0);
    for (const head of heads.values()) expect(head).not.toBe("");
  });

  it("marks every chain as projected by another version", () => {
    // As an upgrade that changes the projection: the new code must project every chain again.
    const marked = stack.psql(
      `with u as (update span_rebuild_cursor set projection_tag = '${OTHER_TAG}' returning 1) select count(*) from u`,
    );
    expect(Number(marked)).toBeGreaterThan(0);
  });

  it("upgrades: the current image migrates the database and has nothing left to apply", async () => {
    current?.stop();
    // The documented upgrade runs `bootstrap-roles` of the new image first.
    const roles = stack.bootstrapRoles(TO_IMAGE ?? "");
    expect(roles.status, roles.output).toBe(0);
    const owner = { CTXFLOW_DATABASE_MIGRATION_URL: ownerUrl() };
    const applied = migrationCount();
    expect(applied).toBeGreaterThan(0);
    const up = stack.run(TO_IMAGE ?? "", ["migrate"], owner);
    expect(up.status, up.output).toBe(0);
    // A release with no new migration applies none; one with new migrations only adds to the table.
    expect(migrationCount()).toBeGreaterThanOrEqual(applied);
    const next = stack.run(TO_IMAGE ?? "", ["migrate"], owner);
    expect(next.status, next.output).toBe(0);
    expect(next.output).toContain("migrate: nothing to apply.");
    // The app role reads the version table and cannot write it.
    const privileges = stack.psql(
      "select privilege_type from information_schema.role_table_grants where table_name = 'goose_db_version' and grantee = 'ctxflow_app'",
    );
    expect(privileges).toBe("SELECT\n");
    current = await stack.serve("new", TO_IMAGE ?? "", serverEnv());
    expect(stack.logOf(current.name)).not.toContain("migrate: applied");
  });

  it("keeps every row of the old server and the head of every ledger chain", () => {
    expect(tableCounts()).toEqual(before.counts);
    for (const [name, env] of envs) {
      expect([name, chainHead(env.id)]).toEqual([name, before.heads.get(name)]);
    }
  });

  it("keeps every ledger span through the upgrade", () => {
    expectLedger();
  });

  it("rebuilds until no chain is pending", async () => {
    if (current === undefined) throw new Error("the new server is not up");
    // The session cookie of the old release is not read by this one: the user signs in again and finds the same data.
    cookie = await signUp(current, userEmail, NEW_LINK_PATH);
    const env = { CTXFLOW_DATABASE_URL: appUrl() };
    // Exit 2: another run (for example the server's own) holds the chains: wait and run again.
    let status = 2;
    const deadline = Date.now() + 180_000;
    while (status === 2 && Date.now() < deadline) {
      const run = stack.run(TO_IMAGE ?? "", ["rebuild"], env);
      status = run.status;
      expect(status, run.output).not.toBe(1);
      if (status === 2) await sleep(3000);
    }
    expect(status).toBe(0);
    const dry = stack.run(TO_IMAGE ?? "", ["rebuild", "--dry-run"], env);
    expect(dry.status, dry.output).toBe(0);
    expect(dry.output).toContain("would rebuild 0 chain(s)");
    // Every chain was projected again: none keeps the other tag (this run or another one did it).
    expect(
      stack.psql(
        `select count(*) from span_rebuild_cursor where projection_tag is null or projection_tag = '${OTHER_TAG}'`,
      ),
    ).toBe("0\n");
  });

  for (const name of CASES) {
    it(`${name}: the read API matches the reference`, async () => {
      if (current === undefined) throw new Error("the new server is not up");
      const env = envs.get(name);
      if (env === undefined) throw new Error("no environment");
      const want = expected[name];
      const base = envBase(env.id);

      const conversations = await listAll<AnalyticsConversationSummaryBody>(
        `${base}/conversations?${WINDOW}&limit=100`,
      );
      expect(conversations).toHaveLength(want.conversations);

      const turns: AnalyticsTurnSummary[] = [];
      for (const c of conversations) {
        turns.push(
          ...(await listAll<AnalyticsTurnSummary>(
            `${base}/conversations/${c.ref}/turns?limit=100`,
          )),
        );
      }
      expect(turns).toHaveLength(want.turns);

      // Tool calls and retrieved chunks as the span-read integration test counts them: from the rows of `span`.
      const [row = ""] = stack
        .psql(
          `select
             (select count(distinct (trace_id, span_id)) from span where environment_id = '${env.id}' and tool_name is not null),
             (select count(distinct (trace_id, span_id)) from span where environment_id = '${env.id}' and tool_name is not null and tool_side = 'client'),
             (select count(distinct (trace_id, span_id)) from span where environment_id = '${env.id}' and tool_name is not null and tool_side = 'server'),
             (select count(*) from span_document where environment_id = '${env.id}' and kind = 'chunk'),
             (select count(*) from span_document where environment_id = '${env.id}' and kind = 'chunk' and declared is not null)`,
        )
        .trim()
        .split("\n");
      const [calls, client, server, chunks, withC1] = row
        .split("|")
        .map(Number);
      expect([calls, client, server, chunks]).toEqual([
        want.tool_calls,
        want.tool_calls_client,
        want.tool_calls_server,
        want.retrieved_chunks,
      ]);
      expect((withC1 ?? 0) > 0).toBe(want.retrieved_chunks > 0);

      await expectUsage(base, name);
    });
  }

  it("keeps the old API key working", async () => {
    if (current === undefined) throw new Error("the new server is not up");
    for (const env of envs.values()) {
      const res = await postTraces(current, env.key, { resourceSpans: [] });
      expect(res.status).toBe(200);
    }
    const bad = await postTraces(current, "ctx_00000000_nope", {
      resourceSpans: [],
    });
    expect(bad.status).toBe(401);
    const projects = await getJson<{ id: string }[]>(
      current,
      cookie,
      "/api/v1/projects",
    );
    expect(projects.map((p) => p.id)).toContain(projectId);
  });

  it("the ledger chain of every environment verifies", async () => {
    if (current === undefined) throw new Error("the new server is not up");
    for (const [name, env] of envs) {
      const verdict = await getJson<{ ok: boolean; checked: number }>(
        current,
        cookie,
        `${envBase(env.id)}/chain/verify`,
      );
      expect([name, verdict.ok]).toEqual([name, true]);
      expect(verdict.checked).toBeGreaterThanOrEqual(expected[name].spans);
    }
  });

  it("reads the organization and the user of the signed-in session", async () => {
    if (current === undefined) throw new Error("the new server is not up");
    const session = await getJson<{ user: { email: string } }>(
      current,
      cookie,
      "/api/v1/auth/session",
    );
    expect(session.user.email).toMatch(/^upgrade-.*@example\.test$/);
  });

  it("ingests a new span after the upgrade and the chain still verifies", async () => {
    if (current === undefined) throw new Error("the new server is not up");
    const env = envs.get("ctxobs");
    if (env === undefined) throw new Error("no environment");
    const spansBefore = Number(
      stack.psql(
        `select count(*) from evidence_event where environment_id = '${env.id}'`,
      ),
    );
    const now = BigInt(Date.now()) * 1_000_000n;
    const res = await postTraces(current, env.key, {
      resourceSpans: [
        {
          resource: { attributes: [] },
          scopeSpans: [
            {
              scope: { name: "upgrade-test" },
              spans: [
                {
                  traceId: randomUUID().replaceAll("-", ""),
                  spanId: randomUUID().replaceAll("-", "").slice(0, 16),
                  name: "after-upgrade",
                  kind: 1,
                  startTimeUnixNano: String(now),
                  endTimeUnixNano: String(now + 1_000_000n),
                },
              ],
            },
          ],
        },
      ],
    });
    expect(res.status, await res.text()).toBe(200);
    expect(
      Number(
        stack.psql(
          `select count(*) from evidence_event where environment_id = '${env.id}'`,
        ),
      ),
    ).toBeGreaterThan(spansBefore);
    const verdict = await getJson<{ ok: boolean }>(
      current,
      cookie,
      `${envBase(env.id)}/chain/verify`,
    );
    expect(verdict.ok).toBe(true);
  });

  it("a second start of the current image applies nothing and is healthy", async () => {
    current?.stop();
    const appliedBefore = migrationCount();
    current = await stack.serve("again", TO_IMAGE ?? "", serverEnv());
    const log = stack.logOf(current.name);
    expect(log).toContain("migrate: nothing to apply.");
    expect(log).not.toContain("migrate: applied");
    expect(migrationCount()).toBe(appliedBefore);
  });

  /** Every item of a paged list, following the cursor. */
  async function listAll<T>(path: string): Promise<T[]> {
    if (current === undefined) throw new Error("no server");
    const items: T[] = [];
    let cursor: string | null = null;
    do {
      const page: Page<T> = await getJson<Page<T>>(
        current,
        cookie,
        cursor === null ? path : `${path}&cursor=${encodeURIComponent(cursor)}`,
      );
      items.push(...page.items);
      cursor = page.nextCursor;
    } while (cursor !== null);
    return items;
  }

  /** retrievals with ids to turns rebuilt, stale context and the omission counts of the fixtures, as the span-read integration test checks them. */
  async function expectUsage(base: string, name: Case): Promise<void> {
    if (current === undefined) throw new Error("no server");
    const usage = expected.usage[name];
    const metrics = await getJson<EnvironmentMetrics>(
      current,
      cookie,
      `${base}/metrics?${WINDOW}`,
    );
    for (const [id, metric] of Object.entries(usage.metrics)) {
      const got = metrics.metrics.find((m) => m.id === id);
      if (id === "stale-context") {
        // Only `ctxobs` carries source reads: its 71 retrieved items are all current, none stale.
        if (name === "ctxobs") {
          expect([id, got?.status, got?.numerator, got?.denominator]).toEqual([
            id,
            "available",
            0,
            71,
          ]);
        } else {
          expect([id, got?.status, got?.numerator]).toEqual([
            id,
            "unavailable",
            null,
          ]);
        }
      } else if ("unavailable" in metric) {
        expect([id, got?.status]).toEqual([id, "unavailable"]);
        expect(got?.reason).toContain(metric.unavailable);
      } else {
        expect([id, got?.numerator, got?.denominator]).toEqual([
          id,
          metric.numerator,
          metric.denominator,
        ]);
      }
    }
    const summary = await getJson<OmissionSummary>(
      current,
      cookie,
      `${base}/omissions/summary?${WINDOW}`,
    );
    for (const [kind, count] of Object.entries(usage.omissions)) {
      const got = summary.kinds.find((k) => k.kind === kind);
      if (kind === "stale_context") {
        expect([kind, got?.status, got?.count]).toEqual(
          name === "ctxobs"
            ? [kind, "available", 0]
            : [kind, "unavailable", null],
        );
      } else if (typeof count === "number") {
        expect([kind, got?.status, got?.count]).toEqual([
          kind,
          "available",
          count,
        ]);
      } else {
        expect([kind, got?.status, got?.count]).toEqual([
          kind,
          "unavailable",
          null,
        ]);
        expect(got?.reason).toContain(count.unavailable);
      }
    }

    // Per conversation: the omissions of the list, grouped by the conversation key (`stale_context` is out of scope here).
    const perConversation = await omissionsByConversation(
      current,
      cookie,
      base,
    );
    const wantByConversation = Object.fromEntries(
      Object.entries(usage.byConversation).flatMap(([key, kinds]) => {
        const kept = Object.fromEntries(
          Object.entries(kinds).filter(([kind]) => kind !== "stale_context"),
        );
        return Object.keys(kept).length === 0 ? [] : [[key, kept]];
      }),
    );
    expect(perConversation).toEqual(wantByConversation);
  }
});
