import { withEnvironment } from "../../utils/tenant";
import type { AgentRef } from "#shared/agent-read";
import { buildCapabilities } from "#shared/signal-capabilities";
import { environmentHealth } from "../../analytics/health.repo";
import {
  listAgents,
  readCapabilityInputs,
  readEnvironmentStatus,
} from "../../analytics/environment.repo";
import { listAppCallRows, listAppCalls } from "../../analytics/app-calls.repo";
import {
  indexHealth,
  recordVersions,
  recordsRead,
  sourceFreshness,
} from "../../analytics/data-views.repo";
import { readNeverRetrieved } from "../../analytics/data-views-retrieval.repo";
import { readDelivered } from "../../analytics/delivered.repo";
import { environmentMetrics } from "../../analytics/metrics.repo";
import { readProvenance } from "../../analytics/provenance.repo";
import { readRecordDetail } from "../../analytics/record-detail.repo";
import { summarizeIgnored } from "../../ingest/ignored";
import { verifyChain } from "../../ledger";
import { listSpans } from "../../trace/trace.repo";
import { os } from "../base";
import { inEnvironment, inSlice, readEnvironment } from "../environment-read";
import { viaTracePage } from "../trace-read";
import { permission } from "../middleware";

export const envReadsRouter = {
  health: os.envReads.health
    .use(permission(readEnvironment))
    .handler(({ input: { environmentId, ...query }, context }) =>
      inSlice(context.tenant, environmentId, query, environmentHealth),
    ),
  metrics: os.envReads.metrics
    .use(permission(readEnvironment))
    .handler(({ input: { environmentId, ...query }, context }) =>
      inSlice(context.tenant, environmentId, query, (tx, chain, q) =>
        environmentMetrics(tx, chain, q),
      ),
    ),
  status: os.envReads.status
    .use(permission(readEnvironment))
    .handler(({ input, context, errors }) =>
      inEnvironment(context.tenant, input.environmentId, async (tx, chain) => {
        const status = await readEnvironmentStatus(tx, context.tenant, chain);
        if (status === null) {
          throw errors.NOT_FOUND({ message: "Environment not found" });
        }
        return status;
      }),
    ),
  capabilities: os.envReads.capabilities
    .use(permission(readEnvironment))
    .handler(async ({ input, context }) => {
      const { rows, ignored, derived } = await withEnvironment(
        context.tenant,
        input.environmentId,
        readCapabilityInputs,
      );
      return buildCapabilities(
        input.environmentId,
        rows,
        summarizeIgnored(ignored, Date.now()),
        derived,
      );
    }),
  agents: os.envReads.agents
    .use(permission(readEnvironment))
    .handler(({ input, context }): Promise<AgentRef[]> => {
      const { environmentId, from, to } = input;
      return withEnvironment(context.tenant, environmentId, (tx, chain) =>
        listAgents(tx, chain, { from, to }),
      );
    }),
  provenance: os.envReads.provenance
    .use(permission(readEnvironment))
    .handler(({ input, context }) => {
      const { environmentId, ...query } = input;
      return inEnvironment(context.tenant, environmentId, (tx, chain) =>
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
    .handler(async ({ input, context }) => {
      const chain = await withEnvironment(
        context.tenant,
        input.environmentId,
        (_tx, c) => Promise.resolve(c),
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
      .handler(({ input: { environmentId, ...query }, context }) =>
        inSlice(context.tenant, environmentId, query, listAppCalls),
      ),
    appCallRows: os.envReads.data.appCallRows
      .use(permission(readEnvironment))
      .handler(({ input: { environmentId, ...query }, context }) =>
        inSlice(context.tenant, environmentId, query, listAppCallRows),
      ),
    delivered: os.envReads.data.delivered
      .use(permission(readEnvironment))
      .handler(({ input: { environmentId, ...query }, context }) =>
        inSlice(context.tenant, environmentId, query, readDelivered),
      ),
    indexHealth: os.envReads.data.indexHealth
      .use(permission(readEnvironment))
      .handler(({ input: { environmentId, ...query }, context }) =>
        inSlice(context.tenant, environmentId, query, indexHealth),
      ),
    neverRetrieved: os.envReads.data.neverRetrieved
      .use(permission(readEnvironment))
      .handler(({ input: { environmentId, ...query }, context }) =>
        inSlice(context.tenant, environmentId, query, readNeverRetrieved),
      ),
    record: os.envReads.data.record
      .use(permission(readEnvironment))
      .handler(async ({ input, context, errors }) => {
        const { environmentId, ...query } = input;
        const detail = await inEnvironment(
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
      .handler(({ input: { environmentId, ...query }, context }) =>
        inSlice(context.tenant, environmentId, query, recordsRead),
      ),
    recordVersions: os.envReads.data.recordVersions
      .use(permission(readEnvironment))
      .handler(({ input: { environmentId, ...query }, context }) =>
        inSlice(context.tenant, environmentId, query, recordVersions),
      ),
    sources: os.envReads.data.sources
      .use(permission(readEnvironment))
      .handler(({ input: { environmentId, ...query }, context }) =>
        inSlice(context.tenant, environmentId, query, sourceFreshness),
      ),
  },
};
