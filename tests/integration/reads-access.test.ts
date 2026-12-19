/**
 * Every read procedure of the contract, over the same cases (`readCases`): which credential may
 * read it, that another organization's ids are a 404 that leaks nothing, the declared errors of
 * its input, and that a read changes nothing.
 */
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { z } from "zod";
import { startServer, type RunningServer } from "./harness.ts";
import { seedEnvironment } from "./seed.ts";
import {
  CHUNK_TURNS,
  RANGE_ALL,
  RANGE_D1,
  RANGE_D2,
  chunkScenario,
  apiProcedures,
  erasureScenario,
  ingestSpans,
  query,
  readOk,
  sid,
  tid,
  envelopeOf,
  readCases,
  requestOf,
  seedReadWorld,
  type Ids,
  type ReadCase,
} from "./reads-fixtures.ts";
import {
  allCredentials,
  api,
  apiCredentials,
  seedWorld,
  snapshotTenant,
  type Credential,
  type World,
} from "./world.ts";
import {
  zAnalyticsActionCallPageBody,
  zAnalyticsActionUsersPageBody,
  zAnalyticsConversationPageBody,
  zAnalyticsToolStatsPageBody,
  zAnalyticsTurnDetailBody,
  zAnalyticsTurnSummary,
  zTracePage,
  zTraceSpanPage,
} from "../../app/src/generated/api/zod.gen";

let admin: postgres.Sql;
let server: RunningServer;
let world: World;
let ids: Ids;
let foreign: Ids;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
  world = await seedWorld(admin, server);
  ids = await seedReadWorld(admin, server, world);
  const b = world.B.tenant;
  foreign = {
    projectId: b.projectId,
    env: b.environmentId,
    recordEnv: b.environmentId,
    actionEnv: b.environmentId,
    conversationRef: "unknown-conversation",
    turnRef: "unknown-turn",
    traceRef: "AAAAAAAAAAAAAAAAAAAAAA",
    runRef: "unknown-run",
  };
}, 300_000);

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

/** The case of `operationId` over A's ids. */
function caseOf(operationId: string, of: Ids = ids): ReadCase {
  const found = readCases(of).find((x) => x.operationId === operationId);
  if (found === undefined) throw new Error(`no case ${operationId}`);
  return found;
}

/** Placeholder ids: the tables below are built before the world exists and only use names and flags. */
const DUMMY: Ids = {
  projectId: "p",
  env: "e",
  recordEnv: "e",
  actionEnv: "e",
  conversationRef: "c",
  turnRef: "t",
  traceRef: "AAAAAAAAAAAAAAAAAAAAAA",
  runRef: "r",
};
const rows = (keep: (c: ReadCase) => boolean = () => true): [string][] =>
  readCases(DUMMY)
    .filter(keep)
    .map((c) => [c.operationId]);

/** GET procedures that are not in the table, with the block that tests them. */
const EXCLUDED: Record<string, string> = {
  getHealth: "reads-instance.test.ts",
  getIngestHealth: "reads-instance.test.ts",
  getLegalLinks: "reads-instance.test.ts",
  getAuthProviders: "auth-methods.test.ts",
  getRebuildStatus: "instance block",
  getDemoAgentStatus: "demo-agent block",
  getEntitlements: "entitlements block",
  getLicenseStatus: "license block",
  getPasswordStatus: "password-signup block",
  getInvitationPreview: "invitation block",
  getAccountDeleteImpact: "delete / purge block",
  listDeletedOrganizations: "delete / purge block",
  listDeletedProjects: "delete / purge block",
  getOrganizationDeleteImpact: "delete / purge block",
  getPendingOrganizationImpact: "delete / purge block",
  getProjectPendingImpact: "delete / purge block",
  getProjectDeleteImpact: "delete / purge block",
  listDeletedEnvironments: "delete / purge block",
  getEnvironmentDeleteImpact: "delete / purge block",
  getEnvironmentPendingImpact: "delete / purge block",
  listApiKeys: "api-credentials block",
  listServiceKeys: "api-credentials block",
  listPersonalTokens: "api-credentials block",
  getOAuthConsentClient: "mcp-oauth block",
  listOAuthConsents: "mcp-oauth block",
  getPipelineRunItemPath: "pipeline-graph.test.ts (needs an item of a run)",
  getSession:
    "organization and session routes (members, invitations, organization blocks)",
  getActiveMember:
    "organization and session routes (members, invitations, organization blocks)",
  getActiveMemberRole:
    "organization and session routes (members, invitations, organization blocks)",
  getFullOrganization:
    "organization and session routes (members, invitations, organization blocks)",
  getInvitation:
    "organization and session routes (members, invitations, organization blocks)",
  getOrganizationOfSession:
    "organization and session routes (members, invitations, organization blocks)",
  listInvitations:
    "organization and session routes (members, invitations, organization blocks)",
  listMembers:
    "organization and session routes (members, invitations, organization blocks)",
  listOrganizations:
    "organization and session routes (members, invitations, organization blocks)",
  listUserInvitations:
    "organization and session routes (members, invitations, organization blocks)",
};

const call = (credential: Credential, c: ReadCase) => {
  const { path, body } = requestOf(c);
  return api(server, credential, c.method, path, body);
};

/** Names of the credentials of A that may call `c`: an owner or an admin when it is `adminOnly`. */
const ADMINS = new Set([
  "cookie:owner",
  "cookie:admin",
  "service-key:admin",
  "personal-token:owner",
]);
const mayCall = (name: string, c: ReadCase) =>
  c.adminOnly !== true || ADMINS.has(name);

describe("read procedures: who may call them (shared/access.ts: every role reads; owner and admin for the user-id lists)", () => {
  it("has a case for every read procedure of the contract, and only for them", () => {
    const procedures = apiProcedures();
    const excluded = Object.keys(EXCLUDED);
    // every exclusion names a procedure that exists
    expect(
      excluded.filter((op) => !procedures.some((p) => p.operationId === op)),
    ).toEqual([]);
    const reads = procedures
      .filter((p) => p.method === "GET" && !(p.operationId in EXCLUDED))
      .map((p) => p.operationId)
      .concat("searchEndUser");
    const table = readCases(DUMMY).map((c) => c.operationId);
    expect([...table].sort()).toEqual([...new Set(reads)].sort());
    // the MCP flag of each case is the one of the contract
    for (const c of readCases(DUMMY)) {
      const declared = procedures.find((p) => p.operationId === c.operationId);
      expect([c.operationId, c.mcp]).toEqual([c.operationId, declared?.expose]);
      expect([c.operationId, c.method]).toEqual([
        c.operationId,
        declared?.method,
      ]);
    }
  });

  it.each(rows())(
    "%s answers 200 to the credentials that may read it and 403 FORBIDDEN to the rest",
    async (op) => {
      const c = caseOf(op);
      for (const { name, credential } of apiCredentials(world.A)) {
        const res = await call(credential, c);
        if (mayCall(name, c)) {
          expect([name, res.status]).toEqual([name, 200]);
        } else {
          expect([name, res.status]).toEqual([name, 403]);
          expect(envelopeOf(res.body)).toMatchObject({
            code: "FORBIDDEN",
            status: 403,
          });
        }
      }
    },
  );

  it.each(rows())(
    "%s answers 401 to no credential and to an ingest key",
    async (op) => {
      const c = caseOf(op);
      const { path } = requestOf(c);
      // a POST carries the Origin the CSRF middleware expects, so the refusal is the authentication's
      const none = await fetch(`${server.baseUrl}${path}`, {
        method: c.method,
        headers: {
          origin: server.baseUrl,
          "content-type": "application/json",
        },
        ...(c.method === "POST"
          ? { body: JSON.stringify(requestOf(c).body) }
          : {}),
      });
      expect(none.status).toBe(401);
      for (const { name, credential } of allCredentials(world.A).filter(
        (x) => x.name === "ingest-key",
      )) {
        const res = await call(credential, c);
        expect([name, res.status]).toEqual([name, 401]);
      }
    },
  );

  it("changes no row of either organization when every read is called by every credential", async () => {
    const beforeA = await snapshotTenant(admin, world.A.tenant.tenantId);
    const beforeB = await snapshotTenant(admin, world.B.tenant.tenantId);
    for (const [op] of rows()) {
      const c = caseOf(op);
      for (const { credential } of apiCredentials(world.A))
        await call(credential, c);
    }
    expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
      beforeA,
    );
    expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
      beforeB,
    );
  });
});

describe("read procedures: another organization's ids", () => {
  it.each(rows((c) => c.scoped))(
    "%s answers 404 NOT_FOUND and leaks nothing of B",
    async (op) => {
      const c = caseOf(op, foreign);
      const beforeA = await snapshotTenant(admin, world.A.tenant.tenantId);
      const beforeB = await snapshotTenant(admin, world.B.tenant.tenantId);
      for (const { name, credential } of apiCredentials(world.A)) {
        const res = await call(credential, c);
        if (!mayCall(name, c)) {
          expect([name, res.status]).toEqual([name, 403]);
          continue;
        }
        expect([name, res.status]).toEqual([name, 404]);
        expect(envelopeOf(res.body)).toMatchObject({
          code: "NOT_FOUND",
          status: 404,
        });
        const text = JSON.stringify(res.body);
        for (const secret of [
          foreign.projectId,
          foreign.env,
          world.B.tenant.tenantId,
        ]) {
          expect(text).not.toContain(secret);
        }
      }
      expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
        beforeA,
      );
      expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
        beforeB,
      );
    },
  );

  it.each(rows((c) => c.scoped))(
    "%s answers 404 for an environment or project id that does not exist (owner)",
    async (op) => {
      const unknown = readCases({
        ...ids,
        projectId: "00000000-0000-4000-8000-000000000000",
        env: "env-does-not-exist",
        recordEnv: "env-does-not-exist",
        actionEnv: "env-does-not-exist",
      }).find((x) => x.operationId === op);
      if (unknown === undefined) throw new Error("case missing");
      const res = await call({ cookie: world.A.cookies.owner }, unknown);
      expect(res.status).toBe(404);
      expect(envelopeOf(res.body).code).toBe("NOT_FOUND");
    },
  );
});

/** The reads with an optional time range: the trace explorer. */
const OPTIONAL_RANGE = new Set(["listSpans", "listTraces"]);
/** Reads that take a required `from` and `to`. */
const rangeCases = (): [string][] =>
  rows((c) => "from" in c.args && !OPTIONAL_RANGE.has(c.operationId));
/** Reads paged with a `cursor`. */
const PAGED = [
  "listConversations",
  "listConversationTurns",
  "listActionCalls",
  "getRecordsRead",
  "listRecordVersions",
  "getSourceFreshness",
  // with no index data this read answers 200 `unavailable` without checking the cursor (question for the owner)
  "getNeverRetrieved",
  "listOmissions",
  "listTraces",
  "listSpans",
  "listPipelineRuns",
  "listCatalogDocuments",
  "listCatalogChunks",
];
const pagedCases = (): [string][] => rows((c) => PAGED.includes(c.operationId));

/** Calls `c` with its args changed and checks the error and that nothing changed. */
async function expectError(
  c: ReadCase,
  args: Record<string, string | number>,
  status: number,
  code: string,
): Promise<unknown> {
  const before = await snapshotTenant(admin, world.A.tenant.tenantId);
  const res = await call({ cookie: world.A.cookies.owner }, { ...c, args });
  expect([c.operationId, res.status]).toEqual([c.operationId, status]);
  const envelope = envelopeOf(res.body);
  expect(envelope).toMatchObject({ code, status });
  expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(before);
  return envelope.data;
}

describe("read procedures: the declared errors of the input", () => {
  it.each(rangeCases())(
    "%s answers 400 VALIDATION without `to`, without `from` and with `from` after `to`",
    async (op) => {
      const c = caseOf(op);
      const { from, to, ...rest } = c.args;
      await expectError(c, { ...rest, from: String(from) }, 400, "VALIDATION");
      await expectError(c, { ...rest, to: String(to) }, 400, "VALIDATION");
      await expectError(
        c,
        { ...rest, from: String(to), to: String(from) },
        400,
        "VALIDATION",
      );
      await expectError(
        c,
        { ...rest, from: "yesterday", to: String(to) },
        400,
        "VALIDATION",
      );
    },
  );

  const PAGE_RULES: [string, Record<string, string | number>][] = [
    ["limit 0", { limit: 0 }],
    ["limit 101", { limit: 101 }],
    ["a malformed cursor", { cursor: "not-a-cursor" }],
  ];
  it.each(
    pagedCases().flatMap(([op]) =>
      PAGE_RULES.map(
        ([rule, extra]): [string, string, Record<string, string | number>] => [
          op,
          rule,
          extra,
        ],
      ),
    ),
  )("%s answers 400 VALIDATION for %s", async (op, _rule, extra) => {
    const c = caseOf(op);
    await expectError(c, { ...c.args, ...extra }, 400, "VALIDATION");
  });

  it.each(
    [
      "listAppCallGroups",
      "listAppCalls",
      "listToolStats",
      "listToolTargets",
      "listRecordVersions",
    ].map((op): [string] => [op]),
  )(
    "%s answers 400 VALIDATION for a window longer than 30 days",
    async (op) => {
      const c = caseOf(op);
      await expectError(
        c,
        { ...c.args, from: "2026-10-01T00:00:00Z", to: "2026-11-02T00:00:00Z" },
        400,
        "VALIDATION",
      );
    },
  );

  it("listTraces answers 200 with a sortScope for a sort no index serves over a long window", async () => {
    const c = caseOf("listTraces");
    const ok = await call(
      { cookie: world.A.cookies.owner },
      { ...c, args: { ...c.args, ...RANGE_ALL, sort: "duration_desc" } },
    );
    expect(ok.status).toBe(200);
    expect(ok.body).toMatchObject({
      sortScope: { limited: false, among: 10000, truncated: false },
    });
  });

  it.each(["listSpans"])(
    "%s answers 400 SORT_WINDOW_TOO_LONG for a sort no index serves over more than one day, and 200 over one day",
    async (op) => {
      const c = caseOf(op);
      const data = await expectError(
        c,
        { ...c.args, ...RANGE_ALL, sort: "duration_desc" },
        400,
        "SORT_WINDOW_TOO_LONG",
      );
      expect(data).toEqual({ code: "sort_window_too_long" });
      const ok = await call(
        { cookie: world.A.cookies.owner },
        { ...c, args: { ...c.args, ...RANGE_D1, sort: "duration_desc" } },
      );
      expect(ok.status).toBe(200);
      const indexed = await call(
        { cookie: world.A.cookies.owner },
        { ...c, args: { ...c.args, ...RANGE_ALL, sort: "oldest" } },
      );
      expect(indexed.status).toBe(200);
    },
  );

  it.each([
    ["listToolTargets", "toolName"],
    ["getRecordDetail", "id"],
    ["getRecordDetail", "source"],
    ["getProvenance", "start"],
    ["listCatalogChunks", "source"],
  ])("%s answers 400 VALIDATION without the required %s", async (op, field) => {
    const c = caseOf(op);
    const args = Object.fromEntries(
      Object.entries(c.args).filter(([k]) => k !== field),
    );
    await expectError(c, args, 400, "VALIDATION");
  });

  it("answers 404 for a conversation, a turn, a trace, a run and a record that the environment does not hold", async () => {
    for (const [op, patch] of [
      ["listConversationTurns", { conversationRef: "unknown-conversation" }],
      ["getTurn", { turnRef: "unknown-turn" }],
      ["getTurnText", { turnRef: "unknown-turn" }],
      ["getTurnNeighbours", { turnRef: "unknown-turn" }],
      ["getTrace", { traceRef: "AAAAAAAAAAAAAAAAAAAAAA" }],
      ["getPipelineRun", { runRef: "unknown-run" }],
      ["getPipelineRunGraph", { runRef: "unknown-run" }],
      ["getRecordDetail", { id: "no-such-record" }],
    ] as const) {
      const c = caseOf(op);
      await expectError(c, { ...c.args, ...patch }, 404, "NOT_FOUND");
    }
  });

  it("answers 404 for an agent the environment never saw", async () => {
    const c = caseOf("getEnvironmentMetrics");
    await expectError(
      c,
      { ...c.args, agent: "no-such-agent" },
      404,
      "NOT_FOUND",
    );
  });
});

/** Waits for the next database minute when less than 2 s of this one remain (the rate window is a minute). */
async function awaitWindowRoom(): Promise<void> {
  const [row] =
    await admin`select 60 - extract(epoch from now())::numeric % 60 as left`;
  const left = Number(row?.left);
  if (left < 2) await new Promise((r) => setTimeout(r, (left + 0.2) * 1000));
}

describe("read procedures: a key at its rate limit", () => {
  let rateKey: { id: string; secret: string };

  beforeAll(async () => {
    const res = await api(
      server,
      { cookie: world.A.cookies.owner },
      "POST",
      "/api/v1/organization/service-keys",
      { name: "rate", role: "admin" },
    );
    expect(res.status).toBe(200);
    rateKey = z.object({ id: z.string(), secret: z.string() }).parse(res.body);
  });

  it.each(rows())(
    "%s answers 429 RATE_LIMITED with Retry-After and leaves every row as it was",
    async (op) => {
      const c = caseOf(op);
      await awaitWindowRoom();
      // the limit is fixed: put the counter of the key at it, in the current window
      await admin`update apikey set request_count = 600, rate_prev_count = 0, rate_window_start = to_timestamp(floor(extract(epoch from now()) / 60) * 60) where id = ${rateKey.id}`;
      const before = await snapshotTenant(admin, world.A.tenant.tenantId);
      const res = await call({ bearer: rateKey.secret }, c);
      expect([op, res.status]).toEqual([op, 429]);
      expect(envelopeOf(res.body)).toMatchObject({
        code: "RATE_LIMITED",
        status: 429,
      });
      const retryAfter = Number(res.headers.get("retry-after"));
      expect(retryAfter).toBeGreaterThanOrEqual(1);
      expect(retryAfter).toBeLessThanOrEqual(60);
      expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
        before,
      );
    },
  );

  it("does not limit a session", async () => {
    await admin`update apikey set request_count = 600 where id = ${rateKey.id}`;
    const res = await call(
      { cookie: world.A.cookies.owner },
      caseOf("listProjects"),
    );
    expect(res.status).toBe(200);
  });
});

describe("read procedures: the window is the time a span was received", () => {
  it("lists a trace and its spans in a window around now, and not in the window of its event time", async () => {
    // T4 happened on day 2 of the scenarios; it is received now, and nothing here moves its receipt time
    const env = await seedEnvironment(admin, world.A.tenant, "unaligned");
    await ingestSpans(
      server,
      env.secret,
      chunkScenario().filter((s) => s.n === CHUNK_TURNS.T4.n),
    );
    const owner = { cookie: world.A.cookies.owner };
    const base = `/api/v1/environments/${env.environmentId}`;
    const hour = 3_600_000;
    const around = {
      from: new Date(Date.now() - hour).toISOString(),
      to: new Date(Date.now() + hour).toISOString(),
    };
    for (const [route, schema] of [
      ["traces", zTracePage],
      ["spans", zTraceSpanPage],
    ] as const) {
      const byEvent = await readOk(
        server,
        owner,
        `${base}/${route}${query(RANGE_D2)}`,
        schema,
      );
      expect([route, byEvent.items]).toEqual([route, []]);
      const byReceipt = await readOk(
        server,
        owner,
        `${base}/${route}${query(around)}`,
        schema,
      );
      expect(byReceipt.items.length, route).toBeGreaterThan(0);
    }
    const traces = await readOk(
      server,
      owner,
      `${base}/traces${query(around)}`,
      zTracePage,
    );
    expect(traces.items.map((t) => t.traceId)).toEqual([tid(CHUNK_TURNS.T4.n)]);
  });
});

describe("read procedures: a pending end-user erasure hides the whole trace of the user", () => {
  let env: Awaited<ReturnType<typeof seedEnvironment>>;
  const owner = () => ({ cookie: world.A.cookies.owner });
  const base = () => `/api/v1/environments/${env.environmentId}`;
  const carolTurn = `${tid(62)}-${sid(62, 1)}`;
  // a window around now: the scenario is received now and nothing moves its receipt time
  const NOW = Date.now();
  const AROUND = {
    from: new Date(NOW - 86_400_000).toISOString(),
    to: new Date(NOW + 3_600_000).toISOString(),
  };

  beforeAll(async () => {
    env = await seedEnvironment(admin, world.A.tenant, "erasure");
    const spans = erasureScenario(NOW);
    // the HTTP span of carol's tool call (label 30) names no user and arrives before the turn that does
    await ingestSpans(
      server,
      env.secret,
      spans.filter((s) => s.n === 61),
    );
    await ingestSpans(
      server,
      env.secret,
      spans.filter((s) => s.n === 62 && s.k === 30),
    );
    await ingestSpans(
      server,
      env.secret,
      spans.filter((s) => s.n === 62 && s.k !== 30),
    );
  }, 120_000);

  /** What the lists show: conversations, calls, tools, users, traces, spans. */
  async function lists() {
    const r = (route: string) => `${base()}/${route}${query(AROUND)}`;
    const conversations = await readOk(
      server,
      owner(),
      r("conversations"),
      zAnalyticsConversationPageBody,
    );
    const calls = await readOk(
      server,
      owner(),
      r("actions/calls"),
      zAnalyticsActionCallPageBody,
    );
    const tools = await readOk(
      server,
      owner(),
      r("actions/tools"),
      zAnalyticsToolStatsPageBody,
    );
    const users = await readOk(
      server,
      owner(),
      r("actions/users"),
      zAnalyticsActionUsersPageBody,
    );
    const traces = await readOk(server, owner(), r("traces"), zTracePage);
    const spans = await readOk(
      server,
      owner(),
      `${r("spans")}&limit=100`,
      zTraceSpanPage,
    );
    return {
      conversations: conversations.items.map((c) => c.key).sort(),
      calls: calls.items.map((c) => c.toolName).sort(),
      tools: tools.items.map((t) => t.toolName).sort(),
      users: users.items.map((u) => u.userRef).sort(),
      traces: traces.items.map((t) => t.traceId).sort(),
      spans: spans.items.map((s) => `${s.traceId}/${s.spanId}`).sort(),
    };
  }
  const BOTH = {
    conversations: ["c-carol", "c-dave"],
    calls: ["t_carol", "t_dave"],
    tools: ["t_carol", "t_dave"],
    users: ["carol", "dave"],
    traces: [tid(61), tid(62)].sort(),
  };

  it("shows both users, then hides carol's lists and details at once, and shows them again after the cancel", async () => {
    const before = await lists();
    expect(before).toMatchObject(BOTH);
    // all of carol's spans are listed: the turn, the tool call and the HTTP span that arrived first
    expect(before.spans.filter((x) => x.startsWith(tid(62)))).toHaveLength(3);
    const carolConversation = (
      await readOk(
        server,
        owner(),
        `${base()}/conversations${query(AROUND)}`,
        zAnalyticsConversationPageBody,
      )
    ).items.find((c) => c.key === "c-carol")?.ref;
    if (carolConversation === undefined)
      throw new Error("no conversation of carol");
    const traceRef = (
      await readOk(
        server,
        owner(),
        `${base()}/traces${query(AROUND)}`,
        zTracePage,
      )
    ).items.find((t) => t.traceId === tid(62))?.traceRef;
    if (traceRef === undefined) throw new Error("no trace of carol");
    const details = [
      `${base()}/turns/${carolTurn}`,
      `${base()}/turns/${carolTurn}/text`,
      `${base()}/turns/${carolTurn}/neighbours`,
      `${base()}/traces/${traceRef}`,
      `${base()}/conversations/${carolConversation}/turns`,
    ];
    for (const path of details) {
      expect([path, (await api(server, owner(), "GET", path)).status]).toEqual([
        path,
        200,
      ]);
    }

    const erase = await api(
      server,
      owner(),
      "POST",
      `/api/v1/projects/${env.projectId}/end-users/erase`,
      { userId: "carol" },
    );
    expect(erase.status).toBe(200);

    const hidden = await lists();
    expect(hidden).toEqual({
      conversations: ["c-dave"],
      calls: ["t_dave"],
      tools: ["t_dave"],
      users: ["dave"],
      traces: [tid(61)],
      spans: before.spans.filter((x) => x.startsWith(tid(61))),
    });
    for (const path of details) {
      const res = await api(server, owner(), "GET", path);
      expect([path, res.status]).toEqual([path, 404]);
      expect(envelopeOf(res.body).code).toBe("NOT_FOUND");
    }
    // the other user's turn is untouched
    const dave = await readOk(
      server,
      owner(),
      `${base()}/turns/${tid(61)}-${sid(61, 1)}`,
      zAnalyticsTurnDetailBody,
    );
    expect(dave.toolCalls.map((t) => t.toolName)).toEqual(["t_dave"]);

    const cancel = await api(
      server,
      owner(),
      "POST",
      `/api/v1/projects/${env.projectId}/end-users/erase/cancel`,
      { userId: "carol" },
    );
    expect(cancel.status).toBe(200);
    expect(await lists()).toEqual(before);
    for (const path of details) {
      expect([path, (await api(server, owner(), "GET", path)).status]).toEqual([
        path,
        200,
      ]);
    }
    const neighbours = await readOk(
      server,
      owner(),
      `${base()}/turns/${carolTurn}/neighbours`,
      z.array(zAnalyticsTurnSummary),
    );
    expect(neighbours.map((t) => t.ref)).toEqual([carolTurn]);
  });
});
