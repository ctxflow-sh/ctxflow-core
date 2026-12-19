import postgres from "postgres";
import { afterAll, beforeAll, expect, inject, it } from "vitest";
import {
  getRaw,
  postTraces,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant } from "./seed.ts";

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

const str = (key: string, value: string) => ({
  key,
  value: { stringValue: value },
});

it("URL secrets never reach stored text, the ledger, the trace view or the export", async () => {
  const t = await seedTenant(admin, "url-redact");
  const traceId = "1af7651916cd43dd8448eb211c80319c";
  const res = await postTraces(server, t.secret, {
    resourceSpans: [
      {
        resource: { attributes: [] },
        scopeSpans: [
          {
            scope: { name: "it" },
            spans: [
              {
                traceId,
                spanId: "00000000000000a1",
                name: "GET",
                kind: 3,
                startTimeUnixNano: "1700000000000000000",
                endTimeUnixNano: "1700000001000000000",
                attributes: [
                  str("url.full", "https://h/p?token=SECRET&x=1"),
                  str(
                    "http.url",
                    "https://u:PASSWD@h/q?token=SECRET#SECRETFRAG",
                  ),
                  str("url.query", "token=SECRET"),
                  str("http.target", "/t?token=SECRET"),
                  str("server.address", "u:PASSWD@h"),
                  str("url.original", "https://u:PASSWD@h/o?token=SECRET"),
                  str("url.path", "/pp?token=SECRET"),
                  str("url.fragment", "SECRET"),
                  str("net.peer.name", "https://u:PASSWD@h/x?token=SECRET"),
                  str("url.domain", "u:PASSWD@h"),
                  str("input.value", "hello"),
                ],
                events: [
                  {
                    timeUnixNano: "1700000000500000000",
                    name: "ev",
                    attributes: [
                      str("url.full", "https://h/e?token=SECRET"),
                      str("url.original", "https://u:PASSWD@h/e?token=SECRET"),
                    ],
                  },
                ],
                links: [
                  {
                    traceId,
                    spanId: "00000000000000b1",
                    attributes: [
                      str("url.full", "https://h/l?token=SECRET"),
                      str("http.url", "https://u:PASSWD@h/l#SECRET"),
                    ],
                  },
                ],
              },
              {
                traceId,
                spanId: "00000000000000a2",
                name: "GET2",
                kind: 3,
                startTimeUnixNano: "1700000000000000000",
                endTimeUnixNano: "1700000001000000000",
                attributes: [
                  {
                    key: "url.full",
                    value: {
                      arrayValue: {
                        values: [{ stringValue: "https://h/?token=SECRET" }],
                      },
                    },
                  },
                ],
              },
            ],
          },
        ],
      },
    ],
  });
  expect(res.status).toBe(200);
  const cookie = await seedSession(admin, t);
  const exp = await (
    await getRaw(server, cookie, `/api/v1/projects/${t.projectId}/export`)
  ).text();
  const list: unknown = await (
    await getRaw(
      server,
      cookie,
      `/api/v1/environments/${t.environmentId}/traces?traceId=${traceId}`,
    )
  ).json();
  const ref = (list as { items: { traceRef: string }[] }).items[0].traceRef;
  const view = await (
    await getRaw(
      server,
      cookie,
      `/api/v1/environments/${t.environmentId}/traces/${ref}`,
    )
  ).text();
  const rows = JSON.stringify(
    await admin`select to_jsonb(s) from span s where project_id = ${t.projectId}`,
  );
  const texts = JSON.stringify(
    await admin`select * from span_text where project_id = ${t.projectId}`,
  );
  const children = JSON.stringify([
    ...(await admin`select attributes from span_event where project_id = ${t.projectId}`),
    ...(await admin`select attributes from span_link where project_id = ${t.projectId}`),
  ]);
  const events = JSON.stringify(
    await admin`select payload from evidence_event where project_id = ${t.projectId}`,
  );
  for (const [name, body] of Object.entries({
    exp,
    view,
    rows,
    children,
    texts,
    events,
  })) {
    for (const secret of ["SECRET", "PASSWD"]) {
      expect(body.includes(secret), `${name} has ${secret}`).toBe(false);
    }
  }
  expect(children).toContain("https://h/e");
  expect(exp).toContain("https://h/p");
  expect(texts).toContain("https://h/p");
  expect(exp).toContain("hello");
});

it("keeps the derived URL parts", async () => {
  const t = await seedTenant(admin, "url-redact-parts");
  const res = await postTraces(server, t.secret, {
    resourceSpans: [
      {
        resource: { attributes: [] },
        scopeSpans: [
          {
            scope: { name: "it" },
            spans: [
              {
                traceId: "2af7651916cd43dd8448eb211c80319c",
                spanId: "00000000000000c1",
                name: "GET",
                kind: 3,
                startTimeUnixNano: "1700000000000000000",
                endTimeUnixNano: "1700000001000000000",
                attributes: [str("url.full", "https://h/p?token=SECRET&x=1")],
              },
            ],
          },
        ],
      },
    ],
  });
  expect(res.status).toBe(200);
  const [row] = await admin<{ host: string | null; target: string | null }[]>`
    select app_host as host, app_target as target from span where project_id = ${t.projectId}`;
  expect(row).toEqual({ host: "h", target: "/p" });
});
