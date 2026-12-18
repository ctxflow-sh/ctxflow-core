/**
 * Contract of the read side of an environment: its health, metrics, ingest status, signals and
 * agents, the data views (index, sources, records, deliveries, app calls), the provenance graph,
 * the received spans and the verification of its evidence chain. Every read is over the span
 * ledger of one environment of the active organization.
 */
import { z } from "zod";
import { agentRefSchema } from "../agent-read";
import {
  capabilitiesParamsSchema,
  environmentCapabilitiesSchema,
} from "../capabilities";
import { chainVerifyResponseSchema } from "../chain-verify";
import {
  appCallRowsPageSchema,
  appCallRowsQuerySchema,
  appCallsPageSchema,
  appCallsQuerySchema,
  dataViewQuerySchema,
  deliveredSchema,
  indexHealthSchema,
  neverRetrievedQuerySchema,
  neverRetrievedSchema,
  recordVersionsPageSchema,
  recordVersionsQuerySchema,
  recordsQuerySchema,
  recordsReadSchema,
  sourceFreshnessSchema,
  sourcesQuerySchema,
} from "../data-views";
import {
  environmentStatusParamsSchema,
  environmentStatusSchema,
} from "../environment-status";
import { healthQuerySchema, healthSummarySchema } from "../health";
import {
  RANGE_ORDER_ISSUE,
  environmentMetricsSchema,
  metricsQuerySchema,
  rangeFields,
  rangeOrdered,
} from "../metrics";
import { provenanceGraphSchema, provenanceQuerySchema } from "../provenance";
import { recordDetailQuerySchema, recordDetailSchema } from "../record-detail";
import { spanPageSchema, spansQuerySchema } from "../trace-read";
import { environmentParams, route } from "./conventions";
import { errors, keyErrors } from "./errors";

/** Window of the agents list: `from` inclusive, `to` exclusive. */
const agentsQuerySchema = z
  .object(rangeFields)
  .refine(rangeOrdered, RANGE_ORDER_ISSUE);

/** Errors of a read with a query: an invalid one, a missing environment (or agent, or record). */
const readErrors = {
  ...keyErrors,
  VALIDATION: errors.VALIDATION,
  NOT_FOUND: errors.NOT_FOUND,
} as const;

/** Errors of a read that takes only the environment in its path. */
const environmentReadErrors = {
  ...keyErrors,
  NOT_FOUND: errors.NOT_FOUND,
} as const;

export const envReadsContract = {
  health: route({
    method: "GET",
    path: "/environments/{environmentId}/health",
    operationId: "getEnvironmentHealth",
    tags: ["Environments"],
    summary: "Health of an environment",
    description:
      'Its landing view: the four tiles (stale context, missing retrieval, never retrieved, failed tools), the secondary figures, at most 5 "Needs attention" rows and the figures that are not measured, and the data side (what was received, the pipeline runs, the artifacts, the freshness of the context), over `from` (inclusive) and `to` (exclusive). One snapshot.',
  })
    .meta({
      status: "done",
      audience: "public",
      scope: "project",
      mcp: {
        expose: true,
        description:
          "Good first read of an environment: its landing view, with what needs attention.",
      },
    })
    .input(environmentParams.and(healthQuerySchema))
    .output(healthSummarySchema)
    .errors(readErrors),
  metrics: route({
    method: "GET",
    path: "/environments/{environmentId}/metrics",
    operationId: "getEnvironmentMetrics",
    tags: ["Environments"],
    summary: "Metrics of an environment",
    description:
      "Each as numerator and denominator, filtered by `from` (inclusive), `to` (exclusive) and `agent`. A metric whose signals are missing is `unavailable` with the reason.",
  })
    .meta({
      status: "done",
      audience: "public",
      scope: "project",
      mcp: { expose: true },
    })
    .input(environmentParams.and(metricsQuerySchema))
    .output(environmentMetricsSchema)
    .errors(readErrors),
  status: route({
    method: "GET",
    path: "/environments/{environmentId}/status",
    operationId: "getEnvironmentStatus",
    tags: ["Environments"],
    summary: "Ingest status of an environment",
    description:
      "The agent and the ingestion apart, or rejected / no key from the keys. Another organization's environment is a 404.",
  })
    .meta({
      status: "done",
      audience: "public",
      scope: "project",
      mcp: { expose: false },
    })
    .input(environmentStatusParamsSchema)
    .output(environmentStatusSchema)
    .errors(environmentReadErrors),
  capabilities: route({
    method: "GET",
    path: "/environments/{environmentId}/capabilities",
    operationId: "getEnvironmentCapabilities",
    tags: ["Environments"],
    summary: "Signals of an environment",
    description:
      "Which ones the core has seen, when, with what coverage, their state (`active`, `stopped`, `never_seen`, `not_collected`), the integration that unlocks the ones that are not active, and what each one enables. Also the attributes the ingest left out in the last 7 days, and the derived rows (calls, record reads and record writes).",
  })
    .meta({
      status: "done",
      audience: "public",
      scope: "project",
      mcp: { expose: false },
    })
    .input(capabilitiesParamsSchema)
    .output(environmentCapabilitiesSchema)
    .errors(environmentReadErrors),
  agents: route({
    method: "GET",
    path: "/environments/{environmentId}/agents",
    operationId: "listEnvironmentAgents",
    tags: ["Environments"],
    summary: "Agents seen in a window",
    description:
      "The options of the `agent` filter, by name: the distinct agent id (`agent_name`, else `agent_key`) of the turn spans received in `[from, to)`. An agent span with an agent or a tool span above it, before any step span, is a sub-agent, not a turn.",
  })
    .meta({
      status: "done",
      audience: "public",
      scope: "project",
      mcp: { expose: true },
    })
    .input(environmentParams.and(agentsQuerySchema))
    .output(z.array(agentRefSchema))
    .errors(readErrors),
  provenance: route({
    method: "GET",
    path: "/environments/{environmentId}/provenance",
    operationId: "getProvenance",
    tags: ["Environments"],
    summary: "Provenance graph of an item, an artifact or a pipeline run",
    description:
      "From a context item (`start=item&turn&call&rank`), an artifact (`start=artifact&kind&ref&version`) or a pipeline run (`start=run&run`), walked `backward` (where it came from) or `forward` (what came of it) up to `depth` steps. At most 40 nodes; siblings above 6 are groups that `expand` opens. Never content: ids, versions, declared names, counts and states.",
  })
    .meta({
      status: "done",
      audience: "public",
      scope: "project",
      mcp: { expose: true },
    })
    .input(environmentParams.and(provenanceQuerySchema))
    .output(provenanceGraphSchema)
    .errors(readErrors),
  spans: route({
    method: "GET",
    path: "/environments/{environmentId}/spans",
    operationId: "listSpans",
    tags: ["Traces"],
    summary: "Received spans of an environment",
    description:
      "Newest first by default, filtered and paged with a cursor. Without `from` and `to` the window is the last 24 hours. A sort other than `newest` and `oldest` needs a window of at most 1 day. A read that takes over 3 seconds is cancelled (503).",
  })
    .meta({
      status: "done",
      audience: "public",
      scope: "project",
      mcp: { expose: true },
    })
    .input(environmentParams.and(spansQuerySchema))
    .output(spanPageSchema)
    .errors({
      ...readErrors,
      UNAVAILABLE: errors.UNAVAILABLE,
      SORT_WINDOW_TOO_LONG: errors.SORT_WINDOW_TOO_LONG,
    }),
  chainVerify: route({
    method: "GET",
    path: "/environments/{environmentId}/chain/verify",
    operationId: "verifyEvidenceChain",
    tags: ["Environments"],
    summary: "Verify the evidence chain of an environment",
    description:
      "From its retention floor to the head, in one snapshot: gapless `seq`, `prev_hash` links, hashes, derived columns, resources and scopes, head. Read-only; reads the whole remaining chain, so owners and admins only.",
  })
    .meta({
      status: "done",
      audience: "public",
      scope: "project",
      mcp: { expose: false },
    })
    .input(environmentParams)
    .output(chainVerifyResponseSchema)
    .errors(environmentReadErrors),
  data: {
    appCalls: route({
      method: "GET",
      path: "/environments/{environmentId}/data/app-calls",
      operationId: "listAppCallGroups",
      tags: ["Data"],
      summary: "App calls grouped by service, protocol, host and route",
      description:
        "The HTTP, database and MCP calls of traces with no turn, grouped by service, protocol, host and route template with counts, median and p95. `from` and `to` are required (at most 30 days apart). Never content: no query, SQL, arguments or results.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(environmentParams.and(appCallsQuerySchema))
      .output(appCallsPageSchema)
      .errors(readErrors),
    appCallRows: route({
      method: "GET",
      path: "/environments/{environmentId}/data/app-calls/calls",
      operationId: "listAppCalls",
      tags: ["Data"],
      summary: "The calls of one app-call group",
      description:
        "The group is named by service, protocol, host and template (an absent key is null), newest first, paginated with a cursor. `from` and `to` are required.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(environmentParams.and(appCallRowsQuerySchema))
      .output(appCallRowsPageSchema)
      .errors(readErrors),
    delivered: route({
      method: "GET",
      path: "/environments/{environmentId}/data/delivered",
      operationId: "getDeliveredContext",
      tags: ["Data"],
      summary: "Chunks given to the model in a range",
      description:
        "Total, per turn, the distribution of turns by chunks delivered and the documents delivered most. Without retrieval ids the figure is `unavailable` with the reason and what unlocks it. Ids and counts only, never content.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(environmentParams.and(dataViewQuerySchema))
      .output(deliveredSchema)
      .errors(readErrors),
    indexHealth: route({
      method: "GET",
      path: "/environments/{environmentId}/data/index-health",
      operationId: "getIndexHealth",
      tags: ["Data"],
      summary: "Health of the index of an environment",
      description:
        "Declared-source coverage of the live chunks, ID stability, changes per day and lag from the source, over `from` (inclusive) and `to` (exclusive). A figure whose signal is missing is `unavailable`, never 0.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(environmentParams.and(dataViewQuerySchema))
      .output(indexHealthSchema)
      .errors(readErrors),
    neverRetrieved: route({
      method: "GET",
      path: "/environments/{environmentId}/data/never-retrieved",
      operationId: "getNeverRetrieved",
      tags: ["Data"],
      summary: "Live chunks that no agent retrieved in a range",
      description:
        "By document or by chunk (`level`), keyset-paged. Without retrieval ids or index writes, with no live chunk, or when the retrieved ids do not match the chunk ids of the index, the figure is `unavailable` with the reason and what unlocks it. Ids, versions and counts only.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(environmentParams.and(neverRetrievedQuerySchema))
      .output(neverRetrievedSchema)
      .errors(readErrors),
    record: route({
      method: "GET",
      path: "/environments/{environmentId}/data/record",
      operationId: "getRecordDetail",
      tags: ["Data"],
      summary: "One record: its writes and reads",
      description:
        "Its latest facts, its writes newest first (version, writer, the turn and tool, the steps around the write and the call that caused it) and the turns that read it. `source` and `id` name the record as stored. 404 when nothing wrote or read it. Ids, versions and names only.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(environmentParams.and(recordDetailQuerySchema))
      .output(recordDetailSchema)
      .errors(readErrors),
    records: route({
      method: "GET",
      path: "/environments/{environmentId}/data/records",
      operationId: "getRecordsRead",
      tags: ["Data"],
      summary: "Records the tools read, by data source",
      description:
        "By declared data source (`ctxflow.data.source`) with the distinct records of each and the ones written. The range is at most the 30 days before its end: an open one is bounded. Paginated with a cursor. Ids and counts only, never the content of a row.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(environmentParams.and(recordsQuerySchema))
      .output(recordsReadSchema)
      .errors(readErrors),
    recordVersions: route({
      method: "GET",
      path: "/environments/{environmentId}/data/record-versions",
      operationId: "listRecordVersions",
      tags: ["Data"],
      summary: "The records of a window one by one",
      description:
        "Latest read, latest written version, writer and time. `from` and `to` are required (at most 30 days apart); `source` keeps one data source. Ids and versions only, never the content of a row.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(environmentParams.and(recordVersionsQuerySchema))
      .output(recordVersionsPageSchema)
      .errors(readErrors),
    sources: route({
      method: "GET",
      path: "/environments/{environmentId}/data/sources",
      operationId: "getSourceFreshness",
      tags: ["Data"],
      summary: "Freshness of the sources of an environment",
      description:
        "Per source the last version, when it changed and whether the index has it; deleted sources that are still in the index first. Paginated with a cursor.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(environmentParams.and(sourcesQuerySchema))
      .output(sourceFreshnessSchema)
      .errors(readErrors),
  },
};
