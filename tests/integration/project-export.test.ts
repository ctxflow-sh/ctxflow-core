import postgres from "postgres";
import { z } from "zod";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import type { OrgRole } from "../../shared/access";
import {
  EXPORT_EVENT_COLUMNS,
  EXPORT_TEXT_COLUMNS,
  exportLineSchema,
  type ExportLine,
} from "./project-export-lines.ts";
import {
  getRaw,
  postTraces,
  runTaskUntil,
  startServer,
  type RunningServer,
} from "./harness.ts";
import {
  api,
  seedWorld,
  snapshotTenant,
  type Credential,
  type World,
} from "./world.ts";
import {
  seedEnvironment,
  seedSession,
  seedTenant,
  type Tenant,
} from "./seed.ts";
import { zInstanceUsageBody } from "../../app/src/generated/api/zod.gen";

let admin: postgres.Sql;
let server: RunningServer;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

/** Text with a comma, quotes and a newline: must survive the CSV round trip. */
const AWKWARD = 'a,b "quoted"\nsecond line';
/** Starts like a spreadsheet formula: CSV prefixes it with `'`, NDJSON keeps it. */
const FORMULA = '=HYPERLINK("http://x")';

/** OTLP/JSON request with `count` spans; each has an input text, so `span_text` gets rows. */
function otlp(prefix: string, count: number, text?: string) {
  const spans = Array.from({ length: count }, (_, i) => ({
    traceId: "0af7651916cd43dd8448eb211c80319c",
    spanId: `${prefix}${i.toString(16).padStart(16 - prefix.length, "0")}`,
    name: "export-it",
    kind: 1,
    startTimeUnixNano: "1700000000000000000",
    endTimeUnixNano: "1700000001000000000",
    attributes: [
      {
        key: "input.value",
        value: { stringValue: text ?? `${prefix} text ${i}` },
      },
    ],
  }));
  return {
    resourceSpans: [
      {
        resource: { attributes: [] },
        scopeSpans: [{ scope: { name: "it" }, spans }],
      },
    ],
  };
}

async function ingest(t: Tenant, prefix: string, count: number, text?: string) {
  const res = await postTraces(server, t.secret, otlp(prefix, count, text));
  expect(res.status).toBe(200);
}

/** Parses every line of an NDJSON body with the shared schema. */
function parseLines(body: string): ExportLine[] {
  return body
    .split("\n")
    .filter((l) => l !== "")
    .map((l) => exportLineSchema.parse(JSON.parse(l)));
}

/** Minimal RFC 4180 parser: quoted fields, doubled quotes, CRLF or LF records. */
function parseCsv(input: string): string[][] {
  const rows: string[][] = [];
  let row: string[] = [];
  let field = "";
  let quoted = false;
  for (let i = 0; i < input.length; i++) {
    const c = input[i];
    if (quoted) {
      if (c === '"' && input[i + 1] === '"') {
        field += '"';
        i++;
      } else if (c === '"') quoted = false;
      else field += c;
    } else if (c === '"') quoted = true;
    else if (c === ",") {
      row.push(field);
      field = "";
    } else if (c === "\r" || c === "\n") {
      if (c === "\r" && input[i + 1] === "\n") i++;
      row.push(field);
      rows.push(row);
      row = [];
      field = "";
    } else field += c;
  }
  if (field !== "" || row.length > 0) rows.push([...row, field]);
  return rows;
}

describe("project export (NDJSON)", () => {
  it("counts match what was ingested and nothing of another project appears", async () => {
    const a1 = await seedTenant(admin, "export-a");
    const a2 = await seedEnvironment(admin, a1, "staging");
    const b = await seedTenant(admin, "export-b");
    // 1,100 spans in one environment: more than one page of the export.
    await ingest(a1, "aa", 1100);
    await ingest(a2, "ab", 3, AWKWARD);
    await ingest(b, "bb", 4);
    const cookie = await seedSession(admin, a1);

    const started = Date.now();
    const res = await getRaw(
      server,
      cookie,
      `/api/v1/projects/${a1.projectId}/export`,
    );
    const body = await res.text();
    const elapsedMs = Date.now() - started;
    console.log(`export of project A: ${elapsedMs} ms`);

    expect(res.status).toBe(200);
    expect(res.headers.get("content-type")).toContain("application/x-ndjson");
    expect(res.headers.get("content-disposition")).toMatch(
      /^attachment; filename="export-a-\d{4}-\d{2}-\d{2}\.ndjson"$/,
    );
    const lines = parseLines(body);
    const [first] = lines;
    const last = lines.at(-1);
    expect(first?.type).toBe("manifest");
    expect(last?.type).toBe("end");

    const events = lines.filter((l) => l.type === "event");
    const texts = lines.filter((l) => l.type === "text");
    const [dbEvents] = await admin<{ n: number }[]>`
      select count(*)::int as n from evidence_event where project_id = ${a1.projectId}`;
    const [dbTexts] = await admin<{ n: number }[]>`
      select count(*)::int as n from span_text where project_id = ${a1.projectId}`;
    expect(events.length).toBe(dbEvents?.n);
    expect(texts.length).toBe(dbTexts?.n);
    // One ledger event per span, plus the resource and scope events.
    expect(events.filter((e) => e.kind === "span").length).toBe(1103);
    expect(texts.length).toBe(1103);
    expect(last).toEqual({
      type: "end",
      counts: { event: events.length, text: texts.length },
    });
    if (first?.type !== "manifest") throw new Error("no manifest");
    expect(first.project.id).toBe(a1.projectId);
    expect(first.environments.map((e) => e.id).sort()).toEqual(
      [a1.environmentId, a2.environmentId].sort(),
    );

    // Per environment, seq is ascending and gapless from 1.
    for (const env of [a1, a2]) {
      const seqs = events
        .filter((e) => e.environment_id === env.environmentId)
        .map((e) => e.seq);
      expect(seqs).toEqual(seqs.map((_, i) => i + 1));
    }
    // Nothing of project B.
    expect(body).not.toContain(b.environmentId);
    expect(body).not.toContain(b.projectId);
    expect(body).not.toContain("bb text");
    const environments = new Set([a1.environmentId, a2.environmentId]);
    for (const l of lines) {
      if (l.type === "event" || l.type === "text") {
        expect(environments.has(l.environment_id)).toBe(true);
      }
    }
  });

  it("CSV: events and text tables, awkward values round-trip, bad query is 400", async () => {
    const a1 = await seedTenant(admin, "export-csv");
    const a2 = await seedEnvironment(admin, a1, "staging");
    await ingest(a1, "ca", 5);
    await ingest(a2, "cb", 2, AWKWARD);
    await ingest(a1, "cc", 1, FORMULA);
    const cookie = await seedSession(admin, a1);
    const base = `/api/v1/projects/${a1.projectId}/export`;

    const events = await getRaw(
      server,
      cookie,
      `${base}?format=csv&type=events`,
    );
    expect(events.headers.get("content-type")).toBe("text/csv; charset=utf-8");
    expect(events.headers.get("content-disposition")).toMatch(
      /^attachment; filename="export-csv-events-\d{4}-\d{2}-\d{2}\.csv"$/,
    );
    const [header, ...eventRows] = parseCsv(await events.text());
    expect(header).toEqual([...EXPORT_EVENT_COLUMNS]);
    const [dbEvents] = await admin<{ n: number }[]>`
      select count(*)::int as n from evidence_event where project_id = ${a1.projectId}`;
    expect(eventRows.length).toBe(dbEvents?.n);
    const payloadCol = EXPORT_EVENT_COLUMNS.indexOf("payload");
    for (const r of eventRows) {
      expect(r.length).toBe(EXPORT_EVENT_COLUMNS.length);
      expect(() => {
        JSON.parse(r[payloadCol] ?? "");
      }).not.toThrow();
    }

    const text = await getRaw(server, cookie, `${base}?format=csv&type=text`);
    expect(text.headers.get("content-disposition")).toContain("-text-");
    const [textHeader, ...textRows] = parseCsv(await text.text());
    expect(textHeader).toEqual([...EXPORT_TEXT_COLUMNS]);
    expect(textRows.length).toBe(8);
    const valueCol = EXPORT_TEXT_COLUMNS.indexOf("value");
    expect(textRows.filter((r) => r[valueCol] === AWKWARD).length).toBe(2);
    expect(textRows.filter((r) => r[valueCol] === `'${FORMULA}`).length).toBe(
      1,
    );

    for (const q of ["?format=csv", "?format=xml", "?format=csv&type=nope"]) {
      const bad = await getRaw(server, cookie, `${base}${q}`);
      await bad.arrayBuffer();
      expect(bad.status).toBe(400);
    }
  });

  it("export: owner and admin get 200, member and viewer 403", async () => {
    const t = await seedTenant(admin, "export-roles");
    const status = async (role: OrgRole) => {
      const cookie = await seedSession(admin, t, undefined, role);
      const res = await getRaw(
        server,
        cookie,
        `/api/v1/projects/${t.projectId}/export`,
      );
      await res.arrayBuffer();
      return res.status;
    };
    expect(await status("owner")).toBe(200);
    expect(await status("admin")).toBe(200);
    expect(await status("member")).toBe(403);
    expect(await status("viewer")).toBe(403);
  });
});

/** Result of {@link exportAs}: the JSON error envelope, or the streamed text of a success. */
interface ExportResponse {
  status: number;
  body: unknown;
  headers: Headers;
}

/** GETs the export as `credential`. `api` cannot be used: it parses any `*json` content type, and NDJSON is not one document. */
async function exportAs(
  srv: RunningServer,
  credential: Credential,
  projectId: string,
  query = "",
): Promise<ExportResponse> {
  const headers: Record<string, string> =
    "cookie" in credential
      ? { cookie: credential.cookie }
      : { authorization: `Bearer ${credential.bearer}` };
  const res = await fetch(
    `${srv.baseUrl}/api/v1/projects/${projectId}/export${query}`,
    { headers },
  );
  const text = await res.text();
  const streamed =
    res.status === 200 ||
    !(res.headers.get("content-type") ?? "").includes("json");
  return {
    status: res.status,
    body: streamed ? text : (JSON.parse(text) as unknown),
    headers: res.headers,
  };
}

/** An error of the export route has the envelope `{ defined, code, status, message }`; the envelope fixes the shape, not `defined`. */
function expectEnvelope(body: unknown, code: string, status: number): void {
  expect(body).toMatchObject({ code, status });
  // The export route is outside the contract: its errors are not declared, so `defined` is false.
  expect(body).toEqual(
    expect.objectContaining({ defined: false, message: expect.any(String) }),
  );
}

describe("project export: contents (X1)", () => {
  it("writes the manifest, the chained ledger rows and the text rows with their stored values, and changes nothing", async () => {
    const w = await seedWorld(admin, server);
    const a1 = w.A.tenant;
    const a2 = await seedEnvironment(admin, a1, "staging");
    const text = "café ✓ text";
    await ingest(a1, "d1", 2, text);
    await ingest(a2, "d2", 1);
    const before = await snapshotTenant(admin, a1.tenantId);
    const ledgerBefore = await admin<{ n: number }[]>`
      select count(*)::int as n from evidence_event where project_id = ${a1.projectId}`;

    const res = await exportAs(
      server,
      { cookie: w.A.cookies.owner },
      a1.projectId,
    );
    expect(res.status).toBe(200);
    const lines = parseLines(String(res.body));
    const [manifest] = lines;
    if (manifest?.type !== "manifest") throw new Error("no manifest");
    expect(manifest.project.id).toBe(a1.projectId);
    // Environments are in creation order.
    expect(manifest.environments.map((e) => e.id)).toEqual([
      a1.environmentId,
      a2.environmentId,
    ]);
    expect(Date.parse(manifest.exported_at)).toBeLessThanOrEqual(Date.now());

    // Ledger rows: every kind, in seq order, each linked to the previous by hash.
    for (const env of [a1, a2]) {
      const rows = lines.flatMap((l) =>
        l.type === "event" && l.environment_id === env.environmentId ? [l] : [],
      );
      expect(new Set(rows.map((r) => r.kind))).toEqual(
        new Set(["span", "resource", "scope"]),
      );
      rows.forEach((row, i) => {
        expect(row.hash).not.toBe("");
        expect(row.content_hash).not.toBe("");
        expect(row.redacted_at).toBeNull();
        expect(row.prev_hash).toBe(i === 0 ? null : rows[i - 1]?.hash);
      });
      const [dbHead] = await admin<{ hash: string }[]>`
        select hash from evidence_chain_head where environment_id = ${env.environmentId}`;
      expect(rows.at(-1)?.hash).toBe(dbHead?.hash);
    }
    // Text rows: the value as stored, its size in bytes, not truncated, not expired.
    const texts = lines.flatMap((l) =>
      l.type === "text" && l.environment_id === a1.environmentId ? [l] : [],
    );
    expect(texts).toHaveLength(2);
    for (const t of texts) {
      expect(t).toMatchObject({
        value: text,
        key: "input.value",
        location: "span",
        position: 0,
        bytes: Buffer.byteLength(text),
        truncated: false,
        expired_at: null,
      });
    }
    // Nothing changed: the export is a read (no limit configured, so no counter either).
    expect(await snapshotTenant(admin, a1.tenantId)).toEqual(before);
    expect(
      await admin<{ n: number }[]>`
        select count(*)::int as n from evidence_event where project_id = ${a1.projectId}`,
    ).toEqual(ledgerBefore);
    expect(
      await admin`select 1 from limit_counter where tenant_id = ${a1.tenantId}`,
    ).toHaveLength(0);
  });

  it("exports expired text as a row with a null value and its expired_at, once the text sweep ran", async () => {
    const t = await seedTenant(admin, "export-expired");
    const cookie = await seedSession(admin, t);
    await ingest(t, "e1", 1, "will expire");
    const settings = await api(
      server,
      { cookie },
      "PATCH",
      `/api/v1/projects/${t.projectId}/settings`,
      { textRetentionDays: 1 },
    );
    expect(settings.status).toBe(200);
    // SQL on purpose: `received_at` is the server clock, and the API cannot make text older.
    await admin`update span_text set received_at = now() - interval '3 days' where project_id = ${t.projectId}`;
    await runTaskUntil(
      server,
      "text:sweep",
      async () =>
        (
          await admin`select 1 from span_text where project_id = ${t.projectId} and value is not null`
        ).length === 0,
    );
    const res = await exportAs(server, { cookie }, t.projectId);
    const texts = parseLines(String(res.body)).flatMap((l) =>
      l.type === "text" ? [l] : [],
    );
    expect(texts).toHaveLength(1);
    expect(texts[0]?.value).toBeNull();
    expect(texts[0]?.expired_at).not.toBeNull();
    expect(texts[0]?.key).toBe("input.value");
  });

  it("does not export a deleted environment", async () => {
    const w = await seedWorld(admin, server);
    const kept = w.A.tenant;
    const gone = await seedEnvironment(admin, kept, "to-delete");
    await ingest(kept, "a7", 1);
    await ingest(gone, "a8", 1);
    const owner: Credential = { cookie: w.A.cookies.owner };
    const del = await api(
      server,
      owner,
      "DELETE",
      `/api/v1/projects/${kept.projectId}/environments/${gone.environmentId}`,
    );
    expect(del.status).toBe(200);
    const res = await exportAs(server, owner, kept.projectId);
    expect(res.status).toBe(200);
    const lines = parseLines(String(res.body));
    const [manifest] = lines;
    if (manifest?.type !== "manifest") throw new Error("no manifest");
    expect(manifest.environments.map((e) => e.id)).toEqual([
      kept.environmentId,
    ]);
    expect(String(res.body)).not.toContain(gone.environmentId);
    expect(
      lines.some(
        (l) => l.type === "event" && l.environment_id === kept.environmentId,
      ),
    ).toBe(true);
  });
});

describe("project export: roles, other organization and invalid input", () => {
  let w: World;
  beforeAll(async () => {
    w = await seedWorld(admin, server);
    await ingest(w.A.tenant, "f1", 1);
    await ingest(w.B.tenant, "f2", 1);
  });

  const roleRows: {
    name: string;
    pick: (w: World) => Credential;
    status: number;
  }[] = [
    {
      name: "cookie:owner",
      pick: (x) => ({ cookie: x.A.cookies.owner }),
      status: 200,
    },
    {
      name: "cookie:admin",
      pick: (x) => ({ cookie: x.A.cookies.admin }),
      status: 200,
    },
    {
      name: "cookie:member",
      pick: (x) => ({ cookie: x.A.cookies.member }),
      status: 403,
    },
    {
      name: "cookie:viewer",
      pick: (x) => ({ cookie: x.A.cookies.viewer }),
      status: 403,
    },
    {
      name: "service-key:admin",
      pick: (x) => ({ bearer: x.A.serviceKeys.admin.secret }),
      status: 200,
    },
    {
      name: "personal-token:owner",
      pick: (x) => ({ bearer: x.A.personalToken.secret }),
      status: 200,
    },
    {
      name: "service-key:member",
      pick: (x) => ({ bearer: x.A.serviceKeys.member.secret }),
      status: 403,
    },
    {
      name: "service-key:viewer",
      pick: (x) => ({ bearer: x.A.serviceKeys.viewer.secret }),
      status: 403,
    },
    {
      name: "ingest-key",
      pick: (x) => ({ bearer: x.A.ingestKey }),
      status: 401,
    },
  ];
  const codes: Record<number, string> = {
    401: "UNAUTHORIZED",
    403: "FORBIDDEN",
    404: "NOT_FOUND",
    400: "VALIDATION",
  };

  it.each(roleRows)(
    "$name gets $status and an error carries the envelope",
    async ({ pick, status }) => {
      const before = await snapshotTenant(admin, w.A.tenant.tenantId);
      const res = await exportAs(server, pick(w), w.A.tenant.projectId);
      expect(res.status).toBe(status);
      if (status !== 200) {
        expectEnvelope(res.body, codes[status] ?? "", status);
      } else {
        expect(res.headers.get("content-type")).toContain(
          "application/x-ndjson",
        );
      }
      expect(await snapshotTenant(admin, w.A.tenant.tenantId)).toEqual(before);
    },
  );

  it.each([
    {
      name: "cookie:owner",
      pick: (x: World): Credential => ({ cookie: x.A.cookies.owner }),
    },
    {
      name: "cookie:admin",
      pick: (x: World): Credential => ({ cookie: x.A.cookies.admin }),
    },
    {
      name: "service-key:admin",
      pick: (x: World): Credential => ({
        bearer: x.A.serviceKeys.admin.secret,
      }),
    },
    {
      name: "personal-token:owner",
      pick: (x: World): Credential => ({ bearer: x.A.personalToken.secret }),
    },
  ])(
    "$name on a project of another organization gets 404 NOT_FOUND and changes neither",
    async ({ pick }) => {
      const before = await snapshotTenant(admin, w.A.tenant.tenantId);
      const otherBefore = await snapshotTenant(admin, w.B.tenant.tenantId);
      const res = await exportAs(server, pick(w), w.B.tenant.projectId);
      expect(res.status).toBe(404);
      expectEnvelope(res.body, "NOT_FOUND", 404);
      expect(String(JSON.stringify(res.body))).not.toContain(
        w.B.tenant.environmentId,
      );
      expect(await snapshotTenant(admin, w.A.tenant.tenantId)).toEqual(before);
      expect(await snapshotTenant(admin, w.B.tenant.tenantId)).toEqual(
        otherBefore,
      );
    },
  );

  it.each([
    { name: "unknown format", query: "?format=xml" },
    { name: "csv without type", query: "?format=csv" },
    { name: "unknown type", query: "?format=csv&type=nope" },
    { name: "type not events or text", query: "?type=spans" },
  ])(
    "$name gets 400 VALIDATION in the envelope and changes nothing",
    async ({ query }) => {
      const before = await snapshotTenant(admin, w.A.tenant.tenantId);
      const res = await exportAs(
        server,
        { cookie: w.A.cookies.owner },
        w.A.tenant.projectId,
        query,
      );
      expect(res.status).toBe(400);
      expectEnvelope(res.body, "VALIDATION", 400);
      expect(await snapshotTenant(admin, w.A.tenant.tenantId)).toEqual(before);
    },
  );
});

describe("project export: daily limit", () => {
  let limited: RunningServer;
  let w: World;
  beforeAll(async () => {
    limited = await startServer({ CTXFLOW_LIMITS_EXPORT_PER_DAY: "2" });
    w = await seedWorld(admin, limited);
  });
  afterAll(() => {
    limited?.process.kill("SIGTERM");
  });

  const usedToday = async (tenantId: string): Promise<number | null> => {
    const rows = await admin<{ used: number }[]>`
      select used::int as used from limit_counter
      where tenant_id = ${tenantId} and name = 'export.per_day' and period = (now() at time zone 'utc')::date`;
    return rows[0]?.used ?? null;
  };
  const usage = async (cookie: string) => {
    const res = await api(limited, { cookie }, "GET", "/api/v1/usage");
    expect(res.status).toBe(200);
    return zInstanceUsageBody.parse(res.body).exports;
  };

  it("counts each export, answers 429 RATE_LIMITED with retry-after when used up, and refused calls do not count", async () => {
    const a = w.A;
    const owner: Credential = { cookie: a.cookies.owner };
    expect(await usedToday(a.tenant.tenantId)).toBeNull();
    expect(await usage(a.cookies.owner)).toMatchObject({ used: 0, limit: 2 });

    // Refused calls (403, 404, 400) leave no count.
    expect(
      (
        await exportAs(
          limited,
          { cookie: a.cookies.member },
          a.tenant.projectId,
        )
      ).status,
    ).toBe(403);
    expect((await exportAs(limited, owner, w.B.tenant.projectId)).status).toBe(
      404,
    );
    expect(
      (await exportAs(limited, owner, a.tenant.projectId, "?format=csv"))
        .status,
    ).toBe(400);
    expect(await usedToday(a.tenant.tenantId)).toBeNull();

    // A key limited to another project gets 404 before the counter moves.
    const project2 = await api(limited, owner, "POST", "/api/v1/projects", {
      name: "second project",
    });
    expect(project2.status).toBe(200);
    const project2Id = z.object({ id: z.string() }).parse(project2.body).id;
    const limitedKey = await api(
      limited,
      owner,
      "POST",
      "/api/v1/organization/service-keys",
      { name: "limited", role: "admin", projectId: project2Id },
    );
    expect(limitedKey.status).toBe(200);
    const limitedSecret = z
      .object({ secret: z.string() })
      .parse(limitedKey.body).secret;
    const notMine = await exportAs(
      limited,
      { bearer: limitedSecret },
      a.tenant.projectId,
    );
    expect(notMine.status).toBe(404);
    expectEnvelope(notMine.body, "NOT_FOUND", 404);
    expect(await usedToday(a.tenant.tenantId)).toBeNull();

    // Two exports are counted: row, usage read back.
    for (const expected of [1, 2]) {
      expect((await exportAs(limited, owner, a.tenant.projectId)).status).toBe(
        200,
      );
      expect(await usedToday(a.tenant.tenantId)).toBe(expected);
      expect(await usage(a.cookies.owner)).toMatchObject({
        used: expected,
        limit: 2,
      });
    }
    // A service key of the same organization shares the count.
    const before = await snapshotTenant(admin, a.tenant.tenantId);
    const third = await exportAs(
      limited,
      { bearer: a.serviceKeys.admin.secret },
      a.tenant.projectId,
    );
    expect(third.status).toBe(429);
    expectEnvelope(third.body, "RATE_LIMITED", 429);
    const retryAfter = Number(third.headers.get("retry-after"));
    expect(retryAfter).toBeGreaterThanOrEqual(1);
    expect(retryAfter).toBeLessThanOrEqual(86_400);
    expect(await usedToday(a.tenant.tenantId)).toBe(2);
    expect(await snapshotTenant(admin, a.tenant.tenantId)).toEqual(before);
    expect(await usage(a.cookies.owner)).toMatchObject({ used: 2, limit: 2 });

    // Another organization has its own count.
    expect(
      (
        await exportAs(
          limited,
          { cookie: w.B.cookies.owner },
          w.B.tenant.projectId,
        )
      ).status,
    ).toBe(200);
    expect(await usedToday(w.B.tenant.tenantId)).toBe(1);
    expect(await usedToday(a.tenant.tenantId)).toBe(2);
  });
});
