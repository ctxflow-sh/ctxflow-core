import type {
  span,
  spanArtifactPair,
  spanArtifactRef,
  spanChunk,
  spanDocument,
  spanEvent,
  spanLink,
} from "../db/schema";
import { parseGraphqlType } from "../../shared/operation-access";
import type { JsonValue } from "../ledger";
import {
  mergeItemSources,
  mergeLlmCalls,
  mergeToolCalls,
  mergeTurns,
} from "../normalize/dedup-merge";
import { boundKey, prepareDrafts } from "../normalize/keys";
import { count, logEvent } from "../normalize/metrics";
import type { AdapterRegistry } from "../normalize/registry";
import { dialectOf } from "../normalize/runner";
import { SpanIndex } from "../normalize/trace-index";
import {
  Attributes,
  MalformedObserverSpan,
  type Adapter,
  type AdapterInput,
  type ArtifactRefDraft,
  type Entities,
  type IndexEventDraft,
  type OperationDraft,
  type PayloadKeyValue,
  type SourceEventDraft,
  type StepDraft,
  type ToolCallDraft,
  type ResourcePayload,
  type ScopePayload,
  type SpanPayload,
} from "../normalize/types";
import {
  boundName,
  nanoToDate,
  nanoToTimestamp,
  nonEmpty,
} from "../normalize/values";
import { describeError } from "../utils/db-errors";
import { requestOf, type RequestFacts } from "./request";
import { readSpanMarks, type SpanMarks } from "./span-marks";

/**
 * The columns `normalizeSpan` fills: every column of `span` but the identity of the row and what the
 * span event itself carries (names, times, status), which `projectEvents` writes. All are required
 * (`null` when the span does not say), so a rebuild overwrites a column an adapter no longer fills.
 */
type SpanColumns = Required<
  Omit<
    typeof span.$inferInsert,
    | "id"
    | "tenantId"
    | "projectId"
    | "environmentId"
    | "traceId"
    | "spanId"
    | "traceRef"
    | "spanRef"
    | "parentSpanId"
    | "name"
    | "kind"
    | "serviceName"
    | "scopeName"
    | "scopeVersion"
    | "startedAt"
    | "endedAt"
    | "receivedAt"
    | "durationMs"
    | "status"
    | "seq"
  >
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

/** A row of `span_artifact_pair`, before the span id is known. */
type SpanArtifactPairValues = Pick<
  typeof spanArtifactPair.$inferInsert,
  "inputPosition" | "outputPosition"
>;

/** A row of `span_chunk`, before the span id is known. */
type SpanChunkValues = Pick<
  typeof spanChunk.$inferInsert,
  "position" | "chunkId" | "textHash"
>;

/** A row of `span_link`, before the span id is known. */
type SpanLinkValues = Pick<
  typeof spanLink.$inferInsert,
  "position" | "linkedTraceId" | "linkedSpanId" | "traceState" | "attributes"
>;

/** A row of `span_event`, before the span id is known. */
type SpanEventValues = Pick<
  typeof spanEvent.$inferInsert,
  | "position"
  | "name"
  | "time"
  | "exceptionType"
  | "exceptionMessage"
  | "attributes"
>;

export interface NormalizedSpan {
  columns: SpanColumns;
  documents: SpanDocumentValues[];
  artifactRefs: SpanArtifactRefValues[];
  artifactPairs: SpanArtifactPairValues[];
  chunks: SpanChunkValues[];
  links: SpanLinkValues[];
  events: SpanEventValues[];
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

/** Latest year Postgres reads from an ISO string with a four digit year. */
const MAX_MICROS = 253_402_300_800_000_000n;

/**
 * An OTLP nanosecond timestamp as RFC 3339 UTC text with microseconds (a JS `Date` keeps only
 * milliseconds). Null when it is not a number, is below 1 ms since the epoch (the span did not say)
 * or is past year 9999.
 */
export function timestampOf(nano: string): string | null {
  if (!/^\d+$/.test(nano)) return null;
  const value = BigInt(nano);
  return value < 1_000_000n || value / 1_000n >= MAX_MICROS
    ? null
    : nanoToTimestamp(nano);
}

/** An event the edge observer reported (`ctxflow.observe.*`), not one derived from a pipeline span. */
const isObserved = (e: { origin: "observer" | "pipeline" }): boolean =>
  e.origin === "observer";
const first = <T>(values: readonly (T | undefined)[]): T | undefined =>
  values.find((v) => v !== undefined);
/** A name an adapter gave, bounded like a mark; undefined when it is absent or empty. */
const orBound = (name: string | undefined): string | undefined => {
  const text = nonEmpty(name);
  return text === undefined ? undefined : boundName(text);
};
const orNull = <T>(value: T | undefined): T | null => value ?? null;

/** Failure logs per window: a hostile body cannot flood the log; the counter keeps counting. */
const FAILURE_LOG_CAP = 20;
const FAILURE_LOG_WINDOW_MS = 60_000;
let failureLogWindowStart = 0;
let failureLogged = 0;
function takeFailureLog(): boolean {
  const now = Date.now();
  if (now - failureLogWindowStart >= FAILURE_LOG_WINDOW_MS) {
    failureLogWindowStart = now;
    failureLogged = 0;
  }
  failureLogged += 1;
  return failureLogged <= FAILURE_LOG_CAP;
}

/**
 * Counts and logs a failing adapter. The counter has its own name (`span_append_adapter_failures`):
 * the normalizer counts the same failure again as `adapter_failures`, so one counter would count it twice.
 */
function reportAdapterFailure(
  adapter: Pick<Adapter, "name" | "version">,
  seq: number,
  error: unknown,
): void {
  count(`span_append_adapter_failures.${adapter.name}@${adapter.version}`);
  if (!takeFailureLog()) return;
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

/** The artifacts of one side of a step, one row per element at the place the span declared. */
const refRows = (
  direction: "input" | "output",
  refs: readonly ArtifactRefDraft[],
): SpanArtifactRefValues[] =>
  refs.map((r, i) => ({
    direction,
    position: r.slot ?? i,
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

/**
 * The step and pipeline columns. A step an adapter selected gives its own values (the step name
 * falls back to the span name there); the marks of the span fill what it left empty.
 */
function stepColumns(
  step: StepDraft | undefined,
  marks: SpanMarks,
): Pick<
  SpanColumns,
  | "stepKind"
  | "stepName"
  | "stepAttempt"
  | "stepDerivation"
  | "stepStatus"
  | "pipelineRef"
  | "pipelineName"
  | "pipelineParentRef"
  | "stepVersionLabel"
  | "stepVersionHash"
  | "stepSourceId"
  | "stepIdMode"
  | "stepChunkerVersion"
  | "stepEmbedModel"
  | "stepTruncated"
  | "stepIgnored"
> {
  const declared = step?.declared ?? {};
  const sourceId = declaredText(declared, "source_id");
  const ignored = declared["ignored"];
  return {
    stepKind: orNull(step?.kind),
    stepName: orBound(step?.name) ?? marks.stepName,
    stepAttempt: step?.attempt ?? marks.stepAttempt,
    stepDerivation: orNull(step?.derivation),
    stepStatus: orNull(step?.status),
    pipelineRef: nonEmpty(step?.pipeline?.ref) ?? marks.pipelineRef,
    pipelineName: orBound(step?.pipeline?.name) ?? marks.pipelineName,
    pipelineParentRef:
      nonEmpty(step?.pipeline?.parentRef) ?? marks.pipelineParentRef,
    stepVersionLabel: orNull(declaredText(declared, "source_version")),
    stepVersionHash: orNull(declaredText(declared, "source_hash")),
    // As declared (raw, like `step.declared`): a reader bounds it where it joins the event tables.
    stepSourceId: orNull(sourceId),
    stepIdMode: orNull(declaredText(declared, "id_mode")),
    stepChunkerVersion: orNull(declaredText(declared, "chunker_version")),
    stepEmbedModel: orNull(declaredText(declared, "embed_model")),
    stepTruncated: step === undefined ? null : declared["truncated"] === true,
    stepIgnored: Array.isArray(ignored) ? ignored : null,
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
  isRecordWrite: boolean,
): Pick<SpanColumns, Extract<keyof SpanColumns, `obs${string}`>> {
  const event = index ?? source;
  let kind: "index_event" | "source_event" | "record_write" | null = null;
  if (index !== undefined) kind = "index_event";
  else if (source !== undefined) kind = "source_event";
  else if (isRecordWrite) kind = "record_write";
  return {
    obsKind: kind,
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

/** An attribute list as a JSON object (the first value of a key wins); null when it is empty. */
function attributesJson(list: readonly PayloadKeyValue[]): JsonValue | null {
  const attributes = new Attributes(list);
  const entries = [...attributes.keys()].flatMap((key) => {
    const value = attributes.json(key);
    return value === undefined ? [] : [[key, value] as const];
  });
  return entries.length === 0 ? null : Object.fromEntries(entries);
}

/** The links of the span, as the ledger keeps them. */
const linkRows = (span: SpanPayload): SpanLinkValues[] =>
  span.links.map((l, position) => ({
    position,
    linkedTraceId: l.traceId,
    linkedSpanId: l.spanId,
    traceState: nonEmpty(l.traceState) ?? null,
    attributes: attributesJson(l.attributes),
  }));

/** The events of the span, as the ledger keeps them (content attributes are not there). */
const eventRows = (span: SpanPayload): SpanEventValues[] =>
  span.events.map((e, position) => {
    const attributes = new Attributes(e.attributes);
    return {
      position,
      name: e.name,
      time: timestampOf(e.timeUnixNano),
      exceptionType: orNull(nonEmpty(attributes.string("exception.type"))),
      exceptionMessage: orNull(
        nonEmpty(attributes.string("exception.message")),
      ),
      attributes: attributesJson(e.attributes),
    };
  });

/**
 * The side of a tool call: a side that is only a default (`sideInferred`) does not count when
 * another draft of the span says it.
 */
function sideOf(
  tools: readonly ToolCallDraft[],
  merged: ToolCallDraft | undefined,
  index: SpanIndex,
): ToolCallDraft["side"] | undefined {
  const declared = tools.filter((t) => t.sideInferred !== true);
  return declared.length === 0
    ? merged?.side
    : mergeToolCalls(declared, index).side;
}

/** The `app_*` columns that come from the call the span makes or the request it serves. */
function appColumns(
  op: OperationDraft | undefined,
  request: RequestFacts,
  spanAttributes: Attributes,
): Pick<SpanColumns, Extract<keyof SpanColumns, `app${string}`>> {
  return {
    appProtocol: orNull(op?.protocol ?? request.appProtocol),
    appOperation: orNull(op?.operation ?? request.appOperation),
    appHost: orNull(op?.host),
    appPort: orNull(op?.port),
    appTarget: orNull(op?.target ?? request.appTarget),
    appTargetTemplate: orNull(op?.targetTemplate),
    appSystem: orNull(op?.system),
    appStatusCode: orNull(op?.statusCode ?? request.appStatusCode),
    appAccess: orNull(op?.access),
    appScheme: orNull(op?.scheme),
    // A request the span serves (`requestOf`) is a SERVER span.
    appSide: orNull(
      op?.side ?? (request.appProtocol === null ? undefined : "server"),
    ),
    appTemplateDerived: orNull(op?.templateDerived),
    appServer: orNull(op?.serverName),
    appDeclaredOp: orNull(op?.declaredOperation),
    appAccessBasis: orNull(op?.accessBasis),
    appProtocolCall: orNull(op?.protocolCall),
    appGraphqlType: orNull(
      op?.graphqlType ??
        parseGraphqlType(spanAttributes.string("graphql.operation.type")),
    ),
    appStatus: orNull(op?.status),
    appAdapter: orNull(op?.prov.adapter),
  };
}

/**
 * Normalizes one span: runs the adapters the registry selects for it and reads the typed columns
 * and the child rows off their drafts. Pure and per span: what needs other spans (turn root, pairing,
 * step scope, clusters) is not here. When several adapters describe the span, each family is merged
 * with the merge the normalizer applies (`mergeTurns`, `mergeLlmCalls`, `mergeToolCalls`) over a
 * trace that holds only this span. A failing adapter is skipped, as the normalizer does: the append
 * must not fail because of it. Cache and reasoning tokens are sub-counts of the input and output
 * ones: stored as the span reports them.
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
  const selected = registry.select(adapterInput);
  const outputs: Entities[] = [];
  for (const adapter of selected) {
    try {
      outputs.push(
        prepareDrafts(adapter.normalize(adapterInput), input.seq, input.span),
      );
    } catch (error) {
      // Same rule as the normalizer: the span keeps what the other adapters say, and the
      // failure is reported (names and counts only, never a payload).
      reportAdapterFailure(adapter, input.seq, error);
    }
  }
  const turns = outputs.flatMap((o) => o.turns);
  const llmCalls = outputs.flatMap((o) => o.llmCalls);
  const tools = outputs.flatMap((o) => o.toolCalls);
  const operations = outputs.flatMap((o) => o.operations);
  const conversations = outputs.flatMap((o) => o.conversations);
  const principals = outputs.flatMap((o) => o.principals);
  const agents = outputs.flatMap((o) => o.agents);
  const steps = outputs.flatMap((o) => o.steps);
  const request = requestOf(
    spanKindName(input.span.kind),
    input.span.name,
    spanAttributes,
  );

  // The merges rank drafts by the depth of their span: the trace is this span alone.
  const index = new SpanIndex([
    {
      spanId: input.span.spanId,
      parentSpanId: input.span.parentSpanId,
      startedAt: nanoToDate(input.span.startTimeUnixNano),
      endedAt: nanoToDate(input.span.endTimeUnixNano),
      kind: input.span.kind,
    },
  ]);
  const turn =
    turns[0] === undefined ? undefined : mergeTurns(turns, index, turns[0]);
  const llm =
    llmCalls.length === 0 ? undefined : mergeLlmCalls(llmCalls, index);
  const tool = tools.length === 0 ? undefined : mergeToolCalls(tools, index);
  const step = steps[0];
  const indexEvent = outputs.flatMap((o) => o.indexEvents).find(isObserved);
  const sourceEvent = outputs.flatMap((o) => o.sourceEvents).find(isObserved);
  const recordEvent = outputs
    .flatMap((o) => o.sourceEvents)
    .find((e) => e.kind === "record");
  const pipelineSpan = outputs.flatMap((o) => o.pipelineSpans)[0];
  const op = operations[0];
  const callId = nonEmpty(spanAttributes.string("gen_ai.tool.call.id"));

  // Marks of the span itself, read from every span; an adapter's value wins, the marks fill the rest.
  const marks = readSpanMarks(spanAttributes);

  const columns: SpanColumns = {
    // `nonEmpty`: an empty adapter value must not hide a mark.
    conversationKey:
      nonEmpty(first(conversations.map((c) => c.conversationKey))) ??
      nonEmpty(turn?.conversationKey) ??
      marks.conversationKey,
    conversationTitle:
      nonEmpty(first(conversations.map((c) => c.title))) ??
      marks.conversationTitle,
    endUserRef:
      nonEmpty(first(principals.map((p) => p.userRef))) ??
      nonEmpty(first(conversations.map((c) => c.userRef))) ??
      marks.endUserRef,
    agentKey: orNull(
      first(agents.map((a) => a.serviceName)) ?? turn?.serviceName,
    ),
    agentName: orNull(first(agents.map((a) => a.name))),
    runtime: orNull(first(agents.map((a) => a.runtime))),
    turnKind: orNull(turn?.kind),
    turnStatus: orNull(turn?.status),
    turnConfidence: orNull(turn?.prov.confidence),
    turnAdapter: orNull(turn?.prov.adapter),
    llmOperation: orNull(llm?.operation),
    llmConfidence: orNull(llm?.prov.confidence),
    transportDialect: orNull(dialectOf(adapterInput, selected)),
    llmProvider: orNull(llm?.provider ?? turn?.provider),
    llmModel: orNull(llm?.model ?? turn?.model),
    llmTokensIn: orNull(llm?.tokensIn ?? turn?.tokensIn),
    llmTokensOut: orNull(llm?.tokensOut ?? turn?.tokensOut),
    llmTokensCacheRead: orNull(llm?.tokensCacheRead ?? turn?.tokensCacheRead),
    llmTokensCacheWrite: orNull(
      llm?.tokensCacheWrite ?? turn?.tokensCacheWrite,
    ),
    llmTokensReasoning: orNull(llm?.tokensReasoning ?? turn?.tokensReasoning),
    toolName: orNull(tool?.toolName),
    toolKind: orNull(tool?.kind),
    toolSide: orNull(sideOf(tools, tool, index)),
    toolCallId: tool === undefined ? null : orNull(callId),
    toolRemote: orNull(tool?.remote),
    toolServer: orNull(tool?.serverName),
    toolDeclaredOp: orNull(tool?.declaredOperation),
    toolStatus: orNull(tool?.status),
    toolConfidence: orNull(tool?.prov.confidence),
    toolAdapter: orNull(tool?.prov.adapter),
    toolSideInferred:
      tool === undefined ? null : tools.every((t) => t.sideInferred === true),
    pairId: orNull(tool?.pairId ?? op?.pairId),
    ...appColumns(op, request, spanAttributes),
    ...stepColumns(step, marks),
    ...observedColumns(
      indexEvent,
      sourceEvent,
      recordEvent,
      steps.some((st) => st.kind === "data-write"),
    ),
  };

  // One document per rank: the drafts of one rank and item merge field by field, as dedup does.
  const documents: SpanDocumentValues[] = mergeItemSources(
    outputs.flatMap((o) => o.contextItems),
    index,
  ).map((item) => ({
    rank: item.rank,
    itemRef: item.itemRef,
    score: orNull(item.score),
    kind: item.kind,
    contentHash: orNull(item.contentHash),
    textHash: orNull(item.textHash),
    declared: orNull(item.declaredC1),
    verifiable: item.verifiable ?? true,
    identified: item.identified ?? true,
  }));
  const documentRef = step?.document;
  const artifactRefs: SpanArtifactRefValues[] = [
    ...refRows("input", step?.inputs ?? []),
    ...refRows("output", step?.outputs ?? []),
    // The document the C1 keys of an upsert name (the unobserved link).
    ...(documentRef === undefined
      ? []
      : [
          {
            direction: "document",
            position: 0,
            artifactKind: documentRef.kind,
            artifactRef: documentRef.ref,
            versionLabel: orNull(documentRef.versionLabel),
            versionHash: orNull(documentRef.hash),
          },
        ]),
  ];
  // The pairs of an explicit derivation, at the places of their two ends; a repeated pair is one row.
  const pairs = new Map<string, SpanArtifactPairValues>();
  for (const { input: from, output: to } of step?.pairs ?? []) {
    if (from.slot === undefined || to.slot === undefined) continue;
    pairs.set(`${from.slot}:${to.slot}`, {
      inputPosition: from.slot,
      outputPosition: to.slot,
    });
  }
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
    documents,
    artifactRefs,
    artifactPairs: [...pairs.values()],
    chunks,
    links: linkRows(input.span),
    events: eventRows(input.span),
  };
}
