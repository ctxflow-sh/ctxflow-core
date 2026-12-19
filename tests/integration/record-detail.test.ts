import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  getJson,
  postTraces,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { pipelineBody, type PipelineSpan } from "./pipeline-spans.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";
import type {
  RecordsDetailBody as RecordDetail,
  RecordsWriteBody as RecordWrite,
} from "../../app/src/generated/api/types.gen";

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

/** A time of the scenario, in the past (the first version of the reader refused writes after "now"). */
const at = (time: string) => `2026-11-20T${time}Z`;

/** A `data.write` of version `version` of the record `crm/<id>`, ended at `at` (+ `micros` microseconds). */
function write(
  label: number,
  id: string,
  version: string,
  time: string,
  atMicros = 0,
): PipelineSpan {
  return {
    name: "data.write",
    service: "crm-sync",
    trace: 100 + label,
    span: 200 + label,
    at: at(time),
    atMicros,
    record: { source: "crm", ids: [id], versions: [version] },
  };
}

const recordUrl = (t: Tenant, query: string) =>
  `/api/v1/environments/${t.environmentId}/data/record?source=crm&id=c1${query}`;

describe("record detail: the writes of one record, paged by keyset", () => {
  it("pages through the writes with a small limit: none skipped, none repeated, ties on the write time included", async () => {
    const tenant = await seedTenant(admin, "rt-record-pages");
    const cookie = await seedSession(admin, tenant);
    // Nine writes of crm/c1, sent out of time order, one request each. Three share the exact
    // microsecond (08:20:00.000000), two share 08:20:00.000005 and two share 08:30:00.
    const writes: PipelineSpan[] = [
      write(5, "c1", "v5", "08:20:00"),
      write(8, "c1", "v8", "08:30:00"),
      write(1, "c1", "v1", "08:00:00"),
      write(7, "c1", "v7", "08:20:00", 5),
      write(3, "c1", "v3", "08:20:00"),
      write(9, "c1", "v9", "08:30:00"),
      write(2, "c1", "v2", "08:10:00"),
      write(6, "c1", "v6", "08:20:00", 5),
      write(4, "c1", "v4", "08:20:00"),
      // Another record of the same source: it never shows in the pages of c1.
      write(10, "c2", "x1", "08:25:00"),
      write(11, "c2", "x2", "08:26:00"),
    ];
    for (const w of writes) {
      expect(
        (await postTraces(server, tenant.secret, pipelineBody(w))).status,
      ).toBe(200);
    }
    const expected = ["v1", "v2", "v3", "v4", "v5", "v6", "v7", "v8", "v9"];

    for (const limit of [2, 4]) {
      const seen: RecordWrite[] = [];
      const summaries: RecordDetail["summary"][] = [];
      let cursor: string | null = null;
      let pages = 0;
      do {
        const page: RecordDetail = await getJson<RecordDetail>(
          server,
          cookie,
          recordUrl(
            tenant,
            `&limit=${limit}${cursor === null ? "" : `&cursor=${cursor}`}`,
          ),
        );
        expect(page.versions.items.length).toBeLessThanOrEqual(limit);
        seen.push(...page.versions.items);
        summaries.push(page.summary);
        cursor = page.versions.nextCursor;
        pages += 1;
        expect(pages).toBeLessThanOrEqual(expected.length);
      } while (cursor !== null);

      expect(pages).toBe(Math.ceil(expected.length / limit));
      // None repeated (a write is its span) and none skipped (every version is there once).
      const spans = seen.map((w) => `${w.span?.traceRef}/${w.span?.spanRef}`);
      expect(new Set(spans).size).toBe(expected.length);
      expect(seen.map((w) => w.version).sort()).toEqual(expected);
      // Newest first.
      const times = seen.map((w) => w.writtenAt);
      expect(times).toEqual([...times].sort().reverse());
      // The facts come with the first page only.
      expect(summaries[0]?.writeCount).toBe(expected.length);
      expect(summaries[0]?.lastWrittenAt).toBe(seen[0]?.writtenAt);
      expect(summaries.slice(1).every((s) => s === null)).toBe(true);
    }
  }, 120_000);

  it("refuses a cursor of the old offset format with a 400", async () => {
    const tenant = await seedTenant(admin, "rt-record-cursor");
    const cookie = await seedSession(admin, tenant);
    expect(
      (
        await postTraces(
          server,
          tenant.secret,
          pipelineBody(write(1, "c1", "v1", "08:00:00")),
        )
      ).status,
    ).toBe(200);
    const offset = Buffer.from(JSON.stringify([2, Date.now()])).toString(
      "base64url",
    );
    const res = await fetch(
      `${server.baseUrl}${recordUrl(tenant, `&cursor=${offset}`)}`,
      { headers: { cookie } },
    );
    expect(res.status).toBe(400);
  }, 60_000);
});
