import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import type { TurnDetail } from "../../shared/agent-read";
import type { EnvironmentMetrics } from "../../shared/metrics";
import type { TurnText } from "../../shared/turn-text";
import {
  getJson,
  ingestFixture,
  sendJson,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession } from "./seed.ts";

let admin: postgres.Sql;
let server: RunningServer;

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

type Attribute = { key: string; value: { stringValue?: string } };
type Request = {
  resourceSpans?: {
    scopeSpans?: {
      spans?: { parentSpanId?: string; attributes?: Attribute[] }[];
    }[];
  }[];
};

const DOCUMENT_ID = /^retrieval\.documents\.(\d+)\.document\.id$/;

/**
 * Adds text to a spike request in place, as an SDK sends it: the prompt and the
 * answer on each root span and the text of each retrieved document.
 */
function addText(body: unknown): void {
  const request = body as Request;
  for (const rs of request.resourceSpans ?? []) {
    for (const ss of rs.scopeSpans ?? []) {
      for (const span of ss.spans ?? []) {
        const attributes = (span.attributes ??= []);
        const texts: Attribute[] = [];
        if (!span.parentSpanId) {
          texts.push(
            { key: "input.value", value: { stringValue: "the question" } },
            { key: "output.value", value: { stringValue: "the answer" } },
          );
        }
        for (const a of attributes) {
          const rank = DOCUMENT_ID.exec(a.key)?.[1];
          if (rank === undefined) continue;
          texts.push({
            key: `retrieval.documents.${rank}.document.content`,
            value: { stringValue: `text of ${a.value.stringValue ?? "?"}` },
          });
        }
        attributes.push(...texts);
      }
    }
  }
}

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

describe("text retention (ADR-014): the scheduled text:sweep", () => {
  it("deletes expired text and leaves metrics and lineage intact", async () => {
    const tenant = await ingestFixture(admin, server, "ctxobs", {
      observe: true,
      transform: addText,
    });
    const cookie = await seedSession(admin, tenant);
    const settings = await sendJson(
      server,
      cookie,
      "PATCH",
      `/api/projects/${tenant.projectId}/settings`,
      { textRetentionDays: 1 },
    );
    expect(settings.status).toBe(200);

    // Two turns with retrieved items: the text of the first expires, the second keeps it.
    const turns = await admin<{ id: number; ref: string; trace_id: string }[]>`
      select t.id::int as id, t.ref, t.trace_id from turn t
      where t.tenant_id = ${tenant.tenantId}
        and exists (select 1 from tool_call c join context_item i on i.tool_call_id = c.id
                    where c.turn_id = t.id)
      order by t.id limit 2`;
    const [expiring, kept] = turns;
    if (expiring === undefined || kept === undefined) {
      throw new Error(
        "the fixture has fewer than two turns with retrieved items",
      );
    }
    const base = `/api/environments/${tenant.environmentId}`;
    const read = async () => ({
      turn: await getJson<TurnDetail>(
        server,
        cookie,
        `${base}/turns/${expiring.ref}`,
      ),
      metrics: await getJson<EnvironmentMetrics>(
        server,
        cookie,
        `${base}/metrics`,
      ),
      text: await getJson<TurnText>(
        server,
        cookie,
        `${base}/turns/${expiring.ref}/text`,
      ),
      keptText: await getJson<TurnText>(
        server,
        cookie,
        `${base}/turns/${kept.ref}/text`,
      ),
    });
    const ledger = async () =>
      (
        await admin<{ n: number; head: string | null }[]>`
          select count(*)::int as n, max(seq)::text as head from evidence_event
          where tenant_id = ${tenant.tenantId}`
      )[0];

    const before = await read();
    const ledgerBefore = await ledger();
    expect(before.text.prompt).toMatchObject({
      state: "stored",
      text: "the question",
    });
    expect(before.text.answer).toMatchObject({
      state: "stored",
      text: "the answer",
    });
    const items = before.text.toolCalls.flatMap((c) => c.items);
    expect(items.length).toBeGreaterThan(0);
    expect(items.every((i) => i.content.state === "stored")).toBe(true);
    expect(before.keptText.prompt.state).toBe("stored");
    expect(
      before.turn.toolCalls.some((c) =>
        c.contextItems.some((i) => i.lineage.sourceState !== "unknown"),
      ),
    ).toBe(true);

    // The text of every trace but `kept` arrived two days ago: past the retention of one day.
    await admin`
      update span_text set received_at = now() - interval '2 days'
      where tenant_id = ${tenant.tenantId} and trace_id <> ${kept.trace_id}`;
    const live = async () =>
      (
        await admin<{ n: number }[]>`
          select count(*)::int as n from span_text
          where tenant_id = ${tenant.tenantId} and trace_id <> ${kept.trace_id}
            and value is not null`
      )[0]?.n ?? 0;
    // The sweep runs every minute.
    const deadline = Date.now() + 150_000;
    while ((await live()) > 0) {
      if (Date.now() > deadline) throw new Error("the text sweep did not run");
      await sleep(1000);
    }

    const after = await read();
    expect(after.text.prompt.state).toBe("expired");
    expect(after.text.prompt.text).toBeNull();
    expect(after.text.answer.state).toBe("expired");
    const expired = after.text.toolCalls.flatMap((c) => c.items);
    expect(expired.every((i) => i.content.state === "expired")).toBe(true);
    // Recent text stays.
    expect(after.keptText).toEqual(before.keptText);
    // Metrics, lineage and the ledger do not change.
    expect(after.turn).toEqual(before.turn);
    expect(after.metrics).toEqual(before.metrics);
    expect(await ledger()).toEqual(ledgerBefore);
  }, 300_000);
});
