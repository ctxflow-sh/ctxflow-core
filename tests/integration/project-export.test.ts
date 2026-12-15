import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import type { OrgRole } from "../../shared/access";
import {
  EXPORT_EVENT_COLUMNS,
  EXPORT_TEXT_COLUMNS,
  exportLineSchema,
  type ExportLine,
} from "../../shared/project-export";
import {
  getRaw,
  postTraces,
  startServer,
  type RunningServer,
} from "./harness.ts";
import {
  seedEnvironment,
  seedSession,
  seedTenant,
  type Tenant,
} from "./seed.ts";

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
      expect(() => JSON.parse(r[payloadCol] ?? "")).not.toThrow();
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
