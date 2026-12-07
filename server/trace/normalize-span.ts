import type {
  span,
  spanArtifactRef,
  spanChunk,
  spanDocument,
} from "../db/schema";
import { boundKey, prepareDrafts } from "../normalize/keys";
import { count, logEvent } from "../normalize/metrics";
import type { AdapterRegistry } from "../normalize/registry";
import {
  Attributes,
  MalformedObserverSpan,
  type Adapter,
  type AdapterInput,
  type ArtifactRefDraft,
  type Entities,
  type IndexEventDraft,
  type SourceEventDraft,
  type StepDraft,
  type ResourcePayload,
  type ScopePayload,
  type SpanPayload,
} from "../normalize/types";
import { nonEmpty } from "../normalize/values";
import { describeError } from "../utils/db-errors";
import { requestOf } from "./request";

/** The normalized columns of a `span` row (everything the span says about itself). */
type SpanColumns = Pick<
  typeof span.$inferInsert,
  | "role"
  | "dialect"
  | "conversationKey"
  | "conversationTitle"
  | "endUserRef"
  | "agentKey"
  | "runtime"
  | "llmProvider"
  | "llmModel"
  | "llmTokensIn"
  | "llmTokensOut"
  | "llmTokensCacheRead"
  | "llmTokensCacheWrite"
  | "llmTokensReasoning"
  | "toolName"
  | "toolKind"
  | "toolSide"
  | "toolCallId"
  | "toolRemote"
  | "toolServer"
  | "toolDeclaredOp"
  | "appProtocol"
  | "appOperation"
  | "appHost"
  | "appPort"
  | "appTarget"
  | "appTargetTemplate"
  | "appSystem"
  | "appStatusCode"
  | "appAccess"
  | "stepName"
  | "stepAttempt"
  | "stepDerivation"
  | "stepStatus"
  | "pipelineRef"
  | "pipelineName"
  | "pipelineParentRef"
  | "stepVersionLabel"
  | "stepVersionHash"
  | "obsOp"
  | "obsLevel"
  | "obsEventId"
  | "obsObservedAt"
  | "obsSince"
  | "obsPollIntervalS"
  | "obsConfigVersion"
  | "obsResync"
  | "obsVersion"
  | "obsIndexName"
  | "obsChunkId"
  | "obsTextHash"
  | "obsSourceName"
  | "obsSourceId"
  | "obsSourceVersion"
  | "obsSourceHash"
  | "obsSourceKind"
  | "obsEtag"
  | "obsLastModified"
  | "obsSize"
  | "obsIdMode"
  | "obsChunkerVersion"
  | "obsEmbedModel"
  | "obsDataSource"
>;

/** A row of `span_document`, before the span id is known. */
type SpanDocumentValues = Pick<
  typeof spanDocument.$inferInsert,
  | "rank"
  | "itemRef"
  | "score"
  | "kind"
  | "contentHash"
  | "textHash"
  | "declared"
  | "verifiable"
  | "identified"
>;

/** A row of `span_artifact_ref`, before the span id is known. */
type SpanArtifactRefValues = Pick<
  typeof spanArtifactRef.$inferInsert,
  | "direction"
  | "position"
  | "artifactKind"
  | "artifactRef"
  | "versionLabel"
  | "versionHash"
>;

/** A row of `span_chunk`, before the span id is known. */
type SpanChunkValues = Pick<
  typeof spanChunk.$inferInsert,
  "position" | "chunkId" | "textHash"
>;

export interface NormalizedSpan {
  columns: SpanColumns;
  documents: SpanDocumentValues[];
  artifactRefs: SpanArtifactRefValues[];
  chunks: SpanChunkValues[];
}

/** What `normalizeSpan` reads: one span event with its resource and scope. */
export interface SpanInput {
  /** `evidence_event.seq` of the span event. */
  seq: number;
  span: SpanPayload;
  resource: ResourcePayload;
  scope: ScopePayload;
  receivedAt: Date;
}

/** OTLP span kind as the name stored in `span.kind`. */
export function spanKindName(kind: number): string {
  return (
    ["unspecified", "internal", "server", "client", "producer", "consumer"][
      kind
    ] ?? "unspecified"
  );
}

/** An event the edge observer reported (`ctxflow.observe.*`), not one derived from a pipeline span. */
const isObserved = (e: { origin: "observer" | "pipeline" }): boolean =>
  e.origin === "observer";
const first = <T>(values: readonly (T | undefined)[]): T | undefined =>
  values.find((v) => v !== undefined);
const orNull = <T>(value: T | undefined): T | null => value ?? null;

/** Counts and logs a failing adapter; same event as the normalizer's, so one alert covers both. */
function reportAdapterFailure(
  adapter: Pick<Adapter, "name" | "version">,
  seq: number,
  error: unknown,
): void {
  count(`adapter_failures.${adapter.name}@${adapter.version}`);
  logEvent(
    "warn",
    "normalize.adapter_failed",
    {
      adapter: adapter.name,
      version: adapter.version,
      seq,
      error: describeError(error),
      stage: "span-append",
      // Attribute key only, never a value.
      ...(error instanceof MalformedObserverSpan
        ? { reason: error.attribute }
        : {}),
    },
    error,
  );
}

/** The artifacts of one side of a step, one row per element. */
const refRows = (
  direction: "input" | "output",
  refs: readonly ArtifactRefDraft[],
): SpanArtifactRefValues[] =>
  refs.map((r, position) => ({
    direction,
    position,
    artifactKind: r.kind,
    artifactRef: r.ref,
    versionLabel: orNull(r.versionLabel),
    versionHash: orNull(r.hash),
  }));

/** A declared key of a step that is text (`declared` also holds flags and lists). */
const declaredText = (
  declared: Readonly<Record<string, unknown>>,
  key: string,
): string | undefined => {
  const value = declared[key];
  return typeof value === "string" ? value : undefined;
};

/** The step and pipeline columns of a span that is a step. */
function stepColumns(
  step: StepDraft | undefined,
): Pick<
  SpanColumns,
  | "stepName"
  | "stepAttempt"
  | "stepDerivation"
  | "stepStatus"
  | "pipelineRef"
  | "pipelineName"
  | "pipelineParentRef"
  | "stepVersionLabel"
  | "stepVersionHash"
> {
  const declared = step?.declared ?? {};
  return {
    stepName: orNull(step?.name),
    stepAttempt: orNull(step?.attempt),
    stepDerivation: orNull(step?.derivation),
    stepStatus: orNull(step?.status),
    pipelineRef: orNull(step?.pipeline?.ref),
    pipelineName: orNull(step?.pipeline?.name),
    pipelineParentRef: orNull(step?.pipeline?.parentRef),
    stepVersionLabel: orNull(declaredText(declared, "source_version")),
    stepVersionHash: orNull(declaredText(declared, "source_hash")),
  };
}

/**
 * The `obs_*` columns: an observer event the span reports (`index.change` or `source.version`),
 * and the data source and kind of the records a `data.write` span writes.
 */
function observedColumns(
  index: IndexEventDraft | undefined,
  source: SourceEventDraft | undefined,
  record: SourceEventDraft | undefined,
): Pick<SpanColumns, Extract<keyof SpanColumns, `obs${string}`>> {
  const event = index ?? source;
  return {
    obsOp: orNull(event?.op),
    obsLevel: orNull(event?.level),
    obsEventId: orNull(event?.eventId),
    obsObservedAt: orNull(event?.observedAt),
    obsSince: orNull(event?.since),
    obsPollIntervalS: orNull(event?.pollIntervalS),
    obsConfigVersion: orNull(event?.configVersion),
    obsResync: orNull(event?.resync),
    obsVersion: orNull(event?.version),
    obsIndexName: orNull(index?.indexName),
    obsChunkId: orNull(index?.chunkId),
    obsTextHash: orNull(index?.textHash),
    obsSourceName: orNull(source?.sourceName),
    obsSourceId: orNull(index?.sourceId ?? source?.sourceId),
    obsSourceVersion: orNull(index?.sourceVersion),
    obsSourceHash: orNull(index?.sourceHash ?? source?.sourceHash),
    obsSourceKind: orNull((source ?? record)?.kind),
    obsEtag: orNull(source?.etag),
    obsLastModified: orNull(source?.lastModified),
    obsSize: orNull(source?.size),
    obsIdMode: orNull(index?.idMode),
    obsChunkerVersion: orNull(index?.chunkerVersion),
    obsEmbedModel: orNull(index?.embedModel),
    obsDataSource: orNull(record?.dataSource),
  };
}

/**
 * Normalizes one span: runs the adapters the registry selects for it and reads the typed columns
 * and the documents off their drafts. Pure and per span: what needs other spans (turn root, pairing,
 * step scope, merging) is not here. A failing adapter is skipped, as the normalizer does: the append
 * must not fail because of it. Cache and reasoning tokens are sub-counts of the input and output ones: stored as the span reports them.
 */
export function normalizeSpan(
  registry: AdapterRegistry,
  input: SpanInput,
): NormalizedSpan {
  const spanAttributes = new Attributes(input.span.attributes);
  const adapterInput: AdapterInput = {
    ...input,
    spanAttributes,
    resourceAttributes: new Attributes(input.resource.attributes),
  };
  const outputs: { adapter: string; out: Entities }[] = [];
  for (const adapter of registry.select(adapterInput)) {
    try {
      outputs.push({
        adapter: adapter.name,
        out: prepareDrafts(
          adapter.normalize(adapterInput),
          input.seq,
          input.span,
        ),
      });
    } catch (error) {
      // Same rule as the normalizer: the span keeps what the other adapters say, and the
      // failure is reported (names and counts only, never a payload).
      reportAdapterFailure(adapter, input.seq, error);
    }
  }
  const turns = outputs.flatMap((o) => o.out.turns);
  const llmCalls = outputs.flatMap((o) => o.out.llmCalls);
  const tools = outputs.flatMap((o) => o.out.toolCalls);
  const operations = outputs.flatMap((o) => o.out.operations);
  const conversations = outputs.flatMap((o) => o.out.conversations);
  const principals = outputs.flatMap((o) => o.out.principals);
  const agents = outputs.flatMap((o) => o.out.agents);
  const request = requestOf(
    spanKindName(input.span.kind),
    input.span.name,
    spanAttributes,
  );

  // The role, and the adapter that decided it. A turn that reads as an agent wins over a
  // chain candidate, a model call over a tool, and an app call comes last.
  const decided = (
    role: string,
    pick: (o: Entities) => unknown[],
  ): { role: string; adapter?: string } | undefined => {
    const found = outputs.find((o) => pick(o.out).length > 0);
    return found === undefined ? undefined : { role, adapter: found.adapter };
  };
  const toolRole = tools[0]?.kind;
  const step = outputs.flatMap((o) => o.out.steps)[0];
  const indexEvent = outputs.flatMap((o) => o.out.indexEvents).find(isObserved);
  const sourceEvent = outputs
    .flatMap((o) => o.out.sourceEvents)
    .find(isObserved);
  const recordEvent = outputs
    .flatMap((o) => o.out.sourceEvents)
    .find((e) => e.kind === "record");
  const pipelineSpan = outputs.flatMap((o) => o.out.pipelineSpans)[0];
  const role =
    decided("turn_agent", (o) => o.turns.filter((t) => t.kind === "agent")) ??
    decided("llm", (o) => o.llmCalls) ??
    (toolRole === undefined
      ? undefined
      : decided(toolRole, (o) => o.toolCalls)) ??
    decided("turn_chain", (o) => o.turns) ??
    decided("index_event", (o) => o.indexEvents.filter(isObserved)) ??
    decided("source_event", (o) => o.sourceEvents.filter(isObserved)) ??
    decided("record_write", (o) =>
      o.steps.filter((st) => st.kind === "data-write"),
    ) ??
    decided("pipeline", (o) => o.steps.filter((st) => st.kind === "run")) ??
    decided("step", (o) => o.steps) ??
    (operations[0] === undefined
      ? undefined
      : decided(`app_${operations[0].protocol}`, (o) => o.operations)) ??
    (request.appProtocol === null
      ? undefined
      : { role: `app_${request.appProtocol}` });

  const usage = [...llmCalls, ...turns];
  const tool = tools[0];
  const op = operations[0];
  const callId = nonEmpty(spanAttributes.string("gen_ai.tool.call.id"));

  const columns: SpanColumns = {
    role: role?.role ?? "other",
    dialect: orNull(role?.adapter),
    conversationKey: orNull(
      first(conversations.map((c) => c.conversationKey)) ??
        first(turns.map((t) => t.conversationKey)),
    ),
    conversationTitle: orNull(first(conversations.map((c) => c.title))),
    endUserRef: orNull(
      first(principals.map((p) => p.userRef)) ??
        first(conversations.map((c) => c.userRef)),
    ),
    agentKey: orNull(
      first(agents.map((a) => a.serviceName)) ??
        first(turns.map((t) => t.serviceName)),
    ),
    runtime: orNull(first(agents.map((a) => a.runtime))),
    llmProvider: orNull(first(usage.map((u) => u.provider))),
    llmModel: orNull(first(usage.map((u) => u.model))),
    llmTokensIn: orNull(first(usage.map((u) => u.tokensIn))),
    llmTokensOut: orNull(first(usage.map((u) => u.tokensOut))),
    llmTokensCacheRead: orNull(first(usage.map((u) => u.tokensCacheRead))),
    llmTokensCacheWrite: orNull(first(usage.map((u) => u.tokensCacheWrite))),
    llmTokensReasoning: orNull(first(usage.map((u) => u.tokensReasoning))),
    toolName: orNull(tool?.toolName),
    toolKind: orNull(tool?.kind),
    toolSide: orNull(tool?.side),
    toolCallId: tool === undefined ? null : orNull(callId),
    toolRemote: orNull(tool?.remote),
    toolServer: orNull(tool?.serverName),
    toolDeclaredOp: orNull(tool?.declaredOperation),
    appProtocol: orNull(op?.protocol ?? request.appProtocol),
    appOperation: orNull(op?.operation ?? request.appOperation),
    appHost: orNull(op?.host),
    appPort: orNull(op?.port),
    appTarget: orNull(op?.target ?? request.appTarget),
    appTargetTemplate: orNull(op?.targetTemplate),
    appSystem: orNull(op?.system),
    appStatusCode: orNull(op?.statusCode ?? request.appStatusCode),
    appAccess: orNull(op?.access),
    ...stepColumns(step),
    ...observedColumns(indexEvent, sourceEvent, recordEvent),
  };

  // One document per rank: the first adapter that names it keeps it.
  const byRank = new Map<number, SpanDocumentValues>();
  for (const item of outputs.flatMap((o) => o.out.contextItems)) {
    if (byRank.has(item.rank)) continue;
    byRank.set(item.rank, {
      rank: item.rank,
      itemRef: item.itemRef,
      score: orNull(item.score),
      kind: item.kind,
      contentHash: orNull(item.contentHash),
      textHash: orNull(item.textHash),
      declared: orNull(item.declaredC1),
      verifiable: item.verifiable ?? true,
      identified: item.identified ?? true,
    });
  }
  const artifactRefs = [
    ...refRows("input", step?.inputs ?? []),
    ...refRows("output", step?.outputs ?? []),
  ];
  // One chunk per declared id: a place with no id has no row, and keeps its text hash position.
  const chunks = (pipelineSpan?.ids ?? []).flatMap(
    (id, position): SpanChunkValues[] =>
      id === ""
        ? []
        : [
            {
              position,
              chunkId: boundKey(id),
              textHash: orNull(pipelineSpan?.textHashes[position] || undefined),
            },
          ],
  );
  return {
    columns,
    documents: [...byRank.values()].sort((a, b) => a.rank - b.rank),
    artifactRefs,
    chunks,
  };
}
