import { withEnvironment, dbOf } from "../../utils/tenant";
import { and, eq, sql } from "drizzle-orm";
import type { AgentRef } from "#shared/agent-read";
import { buildCapabilities } from "#shared/signal-capabilities";
import { environmentHealth } from "../../analytics/health.repo";
import { environment } from "../../db/schema";
import { derivedCapabilities } from "../../analytics/derived-capabilities.repo";
import { listAppCallRows, listAppCalls } from "../../analytics/app-calls.repo";
import {
  indexHealth,
  recordVersions,
  recordsRead,
  sourceFreshness,
} from "../../analytics/data-views.repo";
import { readNeverRetrieved } from "../../analytics/data-views-retrieval.repo";
import { readDelivered } from "../../analytics/delivered.repo";
import { environmentMetrics, signalRows } from "../../analytics/metrics.repo";
import { readProvenance } from "../../analytics/provenance.repo";
import { readRecordDetail } from "../../analytics/record-detail.repo";
import {
  agentIdSql,
  agentRefOf,
  agentTurnSpan,
} from "../../analytics/slice.repo";
import { summarizeIgnored } from "../../ingest/ignored";
import { verifyChain } from "../../ledger";
import { listSpans } from "../../trace/read";
import { readEnvironmentStatuses } from "../../utils/environment-status";
import { os } from "../base";
import { inEnvironment, inSlice, readEnvironment } from "../environment-read";
import { viaH3 } from "../h3-bridge";
import { viaTracePage } from "../trace-read";
import { permission } from "../middleware";

/** Most agents one environment lists; an environment has a handful. */
const MAX_AGENTS = 500;

export const envReadsRouter = {
  health: os.envReads.health
    .use(permission(readEnvironment))
    .handler(({ input: { environmentId, ...query }, context, errors }) =>
      inSlice(errors, context.tenant, environmentId, query, environmentHealth),
    ),
  metrics: os.envReads.metrics
    .use(permission(readEnvironment))
    .handler(({ input: { environmentId, ...query }, context, errors }) =>
      inSlice(errors, context.tenant, environmentId, query, (tx, chain, q) =>
        environmentMetrics(tx, chain, q),
      ),
    ),
  status: os.envReads.status
    .use(permission(readEnvironment))
    .handler(({ input, context, errors }) =>
      inEnvironment(
        errors,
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
      ),
    ),
  capabilities: os.envReads.capabilities
    .use(permission(readEnvironment))
    .handler(async ({ input, context, errors }) => {
      const { rows, ignored, derived } = await viaH3(errors, () =>
        withEnvironment(
          context.tenant,
          input.environmentId,
          // The reads are queued together on the transaction's connection (one round trip).
          async (uow, chain) => {
            const tx = dbOf(uow);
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
    .use(permission(readEnvironment))
    .handler(({ input, context, errors }): Promise<AgentRef[]> => {
      const { environmentId, from, to } = input;
      return viaH3(errors, () =>
        withEnvironment(context.tenant, environmentId, async (uow, chain) => {
          const tx = dbOf(uow);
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
    .use(permission(readEnvironment))
    .handler(({ input, context, errors }) => {
      const { environmentId, ...query } = input;
      return inEnvironment(errors, context.tenant, environmentId, (tx, chain) =>
        readProvenance(tx, chain, query),
      );
    }),
  spans: os.envReads.spans
    .use(permission(readEnvironment))
    .handler(async ({ input, context, errors }) => {
      const { environmentId, ...query } = input;
      return viaTracePage(
        errors,
        context.tenant,
        environmentId,
        query,
        "span",
        listSpans,
      );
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
      .use(permission(readEnvironment))
      .handler(({ input: { environmentId, ...query }, context, errors }) =>
        inSlice(errors, context.tenant, environmentId, query, listAppCalls),
      ),
    appCallRows: os.envReads.data.appCallRows
      .use(permission(readEnvironment))
      .handler(({ input: { environmentId, ...query }, context, errors }) =>
        inSlice(errors, context.tenant, environmentId, query, listAppCallRows),
      ),
    delivered: os.envReads.data.delivered
      .use(permission(readEnvironment))
      .handler(({ input: { environmentId, ...query }, context, errors }) =>
        inSlice(errors, context.tenant, environmentId, query, readDelivered),
      ),
    indexHealth: os.envReads.data.indexHealth
      .use(permission(readEnvironment))
      .handler(({ input: { environmentId, ...query }, context, errors }) =>
        inSlice(errors, context.tenant, environmentId, query, indexHealth),
      ),
    neverRetrieved: os.envReads.data.neverRetrieved
      .use(permission(readEnvironment))
      .handler(({ input: { environmentId, ...query }, context, errors }) =>
        inSlice(
          errors,
          context.tenant,
          environmentId,
          query,
          readNeverRetrieved,
        ),
      ),
    record: os.envReads.data.record
      .use(permission(readEnvironment))
      .handler(async ({ input, context, errors }) => {
        const { environmentId, ...query } = input;
        const detail = await inEnvironment(
          errors,
          context.tenant,
          environmentId,
          (tx, chain) => readRecordDetail(tx, chain, query),
        );
        if (detail === null) {
          throw errors.NOT_FOUND({ message: "Record not found" });
        }
        return detail;
      }),
    records: os.envReads.data.records
      .use(permission(readEnvironment))
      .handler(({ input: { environmentId, ...query }, context, errors }) =>
        inSlice(errors, context.tenant, environmentId, query, recordsRead),
      ),
    recordVersions: os.envReads.data.recordVersions
      .use(permission(readEnvironment))
      .handler(({ input: { environmentId, ...query }, context, errors }) =>
        inSlice(errors, context.tenant, environmentId, query, recordVersions),
      ),
    sources: os.envReads.data.sources
      .use(permission(readEnvironment))
      .handler(({ input: { environmentId, ...query }, context, errors }) =>
        inSlice(errors, context.tenant, environmentId, query, sourceFreshness),
      ),
  },
};
