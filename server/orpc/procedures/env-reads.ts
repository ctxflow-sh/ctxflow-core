import { and, eq, sql } from "drizzle-orm";
import type { AgentRef } from "#shared/agent-read";
import type { MetricsQuery } from "#shared/metrics";
import { buildCapabilities } from "#shared/signal-capabilities";
import { environmentHealth } from "../../analytics/health";
import { environment } from "../../db/schema";
import { derivedCapabilities } from "../../analytics/derived-capabilities";
import { listAppCallRows, listAppCalls } from "../../analytics/app-calls";
import {
  indexHealth,
  recordVersions,
  recordsRead,
  sourceFreshness,
} from "../../analytics/data-views";
import { readNeverRetrieved } from "../../analytics/data-views-retrieval";
import { readDelivered } from "../../analytics/delivered";
import { environmentMetrics, signalRows } from "../../analytics/metrics";
import { readProvenance } from "../../analytics/provenance";
import { readRecordDetail } from "../../analytics/record-detail";
import { agentIdSql, agentRefOf, agentTurnSpan } from "../../analytics/slice";
import { summarizeIgnored } from "../../ingest/ignored";
import { verifyChain } from "../../ledger";
import { isStatementTimeout, readTraceOf } from "../../trace";
import { listSpans, prepareTraceQuery } from "../../trace/read";
import {
  readEnvironmentSliceOf,
  type SliceRead,
} from "../../utils/environment-slice";
import type { TenantContext } from "../../utils/require-permission";
import { readEnvironmentStatuses } from "../../utils/environment-status";
import { os } from "../base";
import { viaH3, type BridgeErrors } from "../h3-bridge";
import { permission } from "../middleware";

/** Most agents one environment lists; an environment has a handful. */
const MAX_AGENTS = 500;

/** The permission of every read of an environment. */
const readsEnvironment = <TOutput>() =>
  permission<TOutput>({ environment: ["read"] });

/**
 * One snapshot read of an environment slice (`readEnvironmentSliceOf`) with the helpers' refusals
 * (a missing environment or agent, a bad cursor) turned into the errors the contract declares.
 */
function slice<Q extends MetricsQuery, T>(
  tenant: TenantContext,
  errors: BridgeErrors,
  environmentId: string,
  query: Q,
  read: SliceRead<Q, T>,
): Promise<T> {
  return viaH3(errors, () =>
    readEnvironmentSliceOf(tenant, environmentId, query, read),
  );
}

export const envReadsRouter = {
  health: os.envReads.health
    .use(readsEnvironment())
    .handler(({ input: { environmentId, ...query }, context, errors }) =>
      slice(context.tenant, errors, environmentId, query, environmentHealth),
    ),
  metrics: os.envReads.metrics
    .use(readsEnvironment())
    .handler(({ input: { environmentId, ...query }, context, errors }) =>
      slice(context.tenant, errors, environmentId, query, (tx, chain, q) =>
        environmentMetrics(tx, chain, q),
      ),
    ),
  status: os.envReads.status
    .use(readsEnvironment())
    .handler(({ input, context, errors }) =>
      viaH3(errors, () =>
        withEnvironment(
          context.tenant,
          input.environmentId,
          async (tx, chain) => {
            const [row] = await readEnvironmentStatuses(
              tx,
              context.tenant,
              chain.projectId,
              input.environmentId,
            );
            if (!row) {
              throw errors.NOT_FOUND({ message: "Environment not found" });
            }
            return row.status;
          },
          { snapshot: true },
        ),
      ),
    ),
  capabilities: os.envReads.capabilities
    .use(readsEnvironment())
    .handler(async ({ input, context, errors }) => {
      const { rows, ignored, derived } = await viaH3(errors, () =>
        withEnvironment(
          context.tenant,
          input.environmentId,
          // The reads are queued together on the transaction's connection (one round trip).
          async (tx, chain) => {
            const rowsQuery = signalRows(tx, chain);
            const ignoredQuery = tx
              .select({ ignored: environment.ignoredAttributes })
              .from(environment)
              .where(
                and(
                  eq(environment.tenantId, chain.tenantId),
                  eq(environment.id, chain.environmentId),
                ),
              );
            const [rows, ignored, derived] = await Promise.all([
              rowsQuery,
              ignoredQuery,
              derivedCapabilities(tx, chain),
            ]);
            return { rows, ignored, derived };
          },
        ),
      );
      return buildCapabilities(
        input.environmentId,
        rows,
        summarizeIgnored(ignored[0]?.ignored, Date.now()),
        derived,
      );
    }),
  agents: os.envReads.agents
    .use(readsEnvironment())
    .handler(({ input, context, errors }): Promise<AgentRef[]> => {
      const { environmentId, from, to } = input;
      return viaH3(errors, () =>
        withEnvironment(context.tenant, environmentId, async (tx, chain) => {
          const rows = await tx.execute<{
            id: string;
            serviceName: string | null;
            name: string | null;
          }>(
            sql`select ${agentIdSql("s")} as id, min(s.service_name) as "serviceName", min(s.agent_name) as name
        from span s
        where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId} and s.environment_id = ${chain.environmentId}
          and s.received_at >= ${from}::timestamptz and s.received_at < ${to}::timestamptz
          and ${agentTurnSpan("s")} and ${agentIdSql("s")} is not null
        group by 1
        order by 1
        limit ${MAX_AGENTS}`,
          );
          return rows.map((r) => agentRefOf(r.id, r.serviceName, r.name));
        }),
      );
    }),
  provenance: os.envReads.provenance
    .use(readsEnvironment())
    .handler(({ input, context, errors }) => {
      const { environmentId, ...query } = input;
      return viaH3(errors, () =>
        withEnvironment(
          context.tenant,
          environmentId,
          (tx, chain) => readProvenance(tx, chain, query),
          { snapshot: true },
        ),
      );
    }),
  spans: os.envReads.spans
    .use(readsEnvironment())
    .handler(async ({ input, context, errors }) => {
      const { environmentId, ...query } = input;
      try {
        return await viaH3(errors, () =>
          readTraceOf(
            context.tenant,
            environmentId,
            async (tx, chain) => prepareTraceQuery(tx, chain, query, "span"),
            async (tx, chain, indexing, prepared) => ({
              ...(await listSpans(tx, chain, query, prepared)),
              indexing,
            }),
          ),
        );
      } catch (error) {
        if (isStatementTimeout(error)) {
          throw errors.UNAVAILABLE({
            message: "Trace query timed out; narrow the filters",
          });
        }
        throw error;
      }
    }),
  chainVerify: os.envReads.chainVerify
    .use(permission({ environment: ["update"] }))
    .handler(async ({ input, context, errors }) => {
      const chain = await viaH3(errors, () =>
        withEnvironment(context.tenant, input.environmentId, (_tx, c) =>
          Promise.resolve(c),
        ),
      );
      const result = await verifyChain(chain);
      return result.ok
        ? {
            ok: true,
            checked: result.length - (result.floor ?? 0),
            ...(result.floor === null ? {} : { floor: result.floor }),
          }
        : {
            ok: false,
            checked: 0,
            error: { seq: result.seq, reason: result.reason },
          };
    }),
  data: {
    appCalls: os.envReads.data.appCalls
      .use(readsEnvironment())
      .handler(({ input: { environmentId, ...query }, context, errors }) =>
        slice(context.tenant, errors, environmentId, query, listAppCalls),
      ),
    appCallRows: os.envReads.data.appCallRows
      .use(readsEnvironment())
      .handler(({ input: { environmentId, ...query }, context, errors }) =>
        slice(context.tenant, errors, environmentId, query, listAppCallRows),
      ),
    delivered: os.envReads.data.delivered
      .use(readsEnvironment())
      .handler(({ input: { environmentId, ...query }, context, errors }) =>
        slice(context.tenant, errors, environmentId, query, readDelivered),
      ),
    indexHealth: os.envReads.data.indexHealth
      .use(readsEnvironment())
      .handler(({ input: { environmentId, ...query }, context, errors }) =>
        slice(context.tenant, errors, environmentId, query, indexHealth),
      ),
    neverRetrieved: os.envReads.data.neverRetrieved
      .use(readsEnvironment())
      .handler(({ input: { environmentId, ...query }, context, errors }) =>
        slice(context.tenant, errors, environmentId, query, readNeverRetrieved),
      ),
    record: os.envReads.data.record
      .use(readsEnvironment())
      .handler(async ({ input, context, errors }) => {
        const { environmentId, ...query } = input;
        const detail = await viaH3(errors, () =>
          withEnvironment(
            context.tenant,
            environmentId,
            (tx, chain) => readRecordDetail(tx, chain, query),
            { snapshot: true },
          ),
        );
        if (detail === null) {
          throw errors.NOT_FOUND({ message: "Record not found" });
        }
        return detail;
      }),
    records: os.envReads.data.records
      .use(readsEnvironment())
      .handler(({ input: { environmentId, ...query }, context, errors }) =>
        slice(context.tenant, errors, environmentId, query, recordsRead),
      ),
    recordVersions: os.envReads.data.recordVersions
      .use(readsEnvironment())
      .handler(({ input: { environmentId, ...query }, context, errors }) =>
        slice(context.tenant, errors, environmentId, query, recordVersions),
      ),
    sources: os.envReads.data.sources
      .use(readsEnvironment())
      .handler(({ input: { environmentId, ...query }, context, errors }) =>
        slice(context.tenant, errors, environmentId, query, sourceFreshness),
      ),
  },
};
