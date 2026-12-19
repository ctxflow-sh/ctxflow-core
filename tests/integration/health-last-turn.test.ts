import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { WINDOW, getJson, postTraces, startServer } from "./harness.ts";
import type { RunningServer } from "./harness.ts";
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

const T0 = 1_800_000_000_000n; // ms, 2027-01-15
const HOUR = 3_600_000n;

const attr = (key: string, value: string) => ({
  key,
  value: { stringValue: value },
});

/** One agent turn that starts `hour` hours after T0. */
function turn(n: number, hour: number) {
  const hex = n.toString(16).padStart(2, "0");
  const start = (T0 + BigInt(hour) * HOUR) * 1_000_000n;
  return {
    resourceSpans: [
      {
        resource: { attributes: [attr("service.name", "last-turn-agent")] },
        scopeSpans: [
          {
            scope: { name: "ctxflow-otel" },
            spans: [
              {
                traceId: `${hex}${"ab".repeat(15)}`,
                spanId: `${hex}${"1".padStart(14, "0")}`,
                parentSpanId: "",
                name: "agent.turn",
                kind: 1,
                startTimeUnixNano: String(start),
                endTimeUnixNano: String(start + 5_000_000_000n),
                attributes: [
                  attr("user.id", "alice"),
                  attr("session.id", `conv-${n}`),
                  attr("ctxflow.agent.operation", "invoke"),
                ],
                status: { code: 0 },
              },
            ],
          },
        ],
      },
    ],
  };
}

describe("environment health", () => {
  it("lastTurnAt is the start of the newest turn, whatever order the turns arrived in", async () => {
    const t = await seedTenant(admin, "last-turn");
    const cookie = await seedSession(admin, t);
    // The newest turn (hour 5) arrives first, an older one (hour 0) last: the last received is not the newest.
    for (const body of [turn(1, 5), turn(2, 2), turn(3, 0)]) {
      expect((await postTraces(server, t.secret, body)).status).toBe(200);
    }
    const health = await getJson<{ lastTurnAt: string | null }>(
      server,
      cookie,
      `/api/v1/environments/${t.environmentId}/health?${WINDOW}`,
    );
    expect(health.lastTurnAt).not.toBeNull();
    expect(new Date(health.lastTurnAt ?? "").getTime()).toBe(
      Number(T0 + 5n * HOUR),
    );
  }, 120_000);

  it("lastTurnAt stays the newest turn after a backfill of many older turns received later", async () => {
    const t = await seedTenant(admin, "last-turn-backfill");
    const cookie = await seedSession(admin, t);
    expect((await postTraces(server, t.secret, turn(1, 50))).status).toBe(200);
    // One request with 40 older turns, all received after the newest one.
    const backfill = {
      resourceSpans: Array.from(
        { length: 40 },
        (_, i) => turn(i + 2, i).resourceSpans[0],
      ),
    };
    expect((await postTraces(server, t.secret, backfill)).status).toBe(200);
    const health = await getJson<{ lastTurnAt: string | null }>(
      server,
      cookie,
      `/api/v1/environments/${t.environmentId}/health?${WINDOW}`,
    );
    expect(new Date(health.lastTurnAt ?? "").getTime()).toBe(
      Number(T0 + 50n * HOUR),
    );
  }, 120_000);
});
