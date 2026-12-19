/** Builders of one OTLP/JSON trace from a short spec per span, and the reads of its turn through the API. */
import type postgres from "postgres";
import { expect } from "vitest";
import { stableRef } from "../support/ref.ts";
import { getJson, postTraces, type RunningServer } from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";
import type {
  AnalyticsTurnDetailBody,
  TraceDetail,
} from "../../app/src/generated/api/types.gen";

export type Attr = string | number;

export interface SpanSpec {
  id: string;
  parent?: string;
  name: string;
  scope: string;
  kind?: number;
  from: number;
  to: number;
  attrs: Record<string, Attr>;
  /** OTLP status code: 0 unset (default), 1 ok, 2 error. */
  status?: number;
}

const T0 = 1_800_000_000_000n;

function attribute(key: string, value: Attr) {
  return typeof value === "string"
    ? { key, value: { stringValue: value } }
    : { key, value: { intValue: String(value) } };
}

/** One OTLP request with every span of one trace, grouped by instrumentation scope. */
export function spansBody(traceId: string, spans: SpanSpec[], service: string) {
  const scopes = [...new Set(spans.map((s) => s.scope))];
  return {
    resourceSpans: [
      {
        resource: { attributes: [attribute("service.name", service)] },
        scopeSpans: scopes.map((scope) => ({
          scope: { name: scope },
          spans: spans
            .filter((s) => s.scope === scope)
            .map((s) => ({
              traceId,
              spanId: s.id,
              parentSpanId: s.parent ?? "",
              name: s.name,
              kind: s.kind ?? 1,
              startTimeUnixNano: String(T0 + BigInt(s.from) * 1_000_000n),
              endTimeUnixNano: String(T0 + BigInt(s.to) * 1_000_000n),
              attributes: Object.entries(s.attrs).map(([k, v]) =>
                attribute(k, v),
              ),
              status: { code: s.status ?? 0 },
            })),
        })),
      },
    ],
  };
}

/** An environment that holds one ingested trace, and a signed-in session on it. */
export interface IngestedTrace {
  tenant: Tenant;
  cookie: string;
  traceId: string;
}

const apiOf = (t: Tenant) => `/api/v1/environments/${t.environmentId}`;

/** Seeds a tenant, ingests one trace through the OTLP route and signs in. */
export async function ingestTrace(
  admin: postgres.Sql,
  server: Pick<RunningServer, "baseUrl">,
  label: string,
  traceId: string,
  spans: SpanSpec[],
  service = "merge-agent",
): Promise<IngestedTrace> {
  const tenant = await seedTenant(admin, label);
  expect(
    (
      await postTraces(
        server,
        tenant.secret,
        spansBody(traceId, spans, service),
      )
    ).status,
  ).toBe(200);
  return { tenant, cookie: await seedSession(admin, tenant), traceId };
}

/** The one turn of an ingested trace, as the API shows it. */
export async function readTurn(
  server: Pick<RunningServer, "baseUrl">,
  read: IngestedTrace,
): Promise<AnalyticsTurnDetailBody> {
  const detail = await getJson<TraceDetail>(
    server,
    read.cookie,
    `${apiOf(read.tenant)}/traces/${stableRef(read.tenant.environmentId, read.traceId)}`,
  );
  expect(detail.links.turns).toHaveLength(1);
  return getJson<AnalyticsTurnDetailBody>(
    server,
    read.cookie,
    `${apiOf(read.tenant)}/turns/${detail.links.turns[0]?.ref}`,
  );
}
