/**
 * The three ingestion runs of the sample (one pipeline, `kb-ingest`): the initial load of the
 * corpus, a re-ingestion where two documents changed, and a run that fails (one step retried, the
 * write to the index lost). Spans follow the shape of the ctxflow SDK: `ingest.run` > `ingest.document` >
 * parse, chunk, embed, upsert, with deterministic chunk ids.
 */
import {
  CORPUS,
  chunkId,
  sourceHash,
  textHash,
  versionOf,
  type CorpusDoc,
  type DocVersion,
} from "./corpus.ts";
import { KIND, type Attrs, type Rng, type SampleSpan } from "./otlp.ts";

const SERVICE = "kb-ingest";
const PIPELINE = "kb-ingest";
const EMBED_MODEL = "intfloat/multilingual-e5-small";
const CHUNKER = "llamaindex-sentence-128-20";

/** What one run does with the corpus. */
interface RunPlan {
  id: string;
  startMs: number;
  /** Documents that changed in this run, with the revision they get; the others are skipped. */
  changed: ReadonlyMap<string, string>;
  /** The run rebuilds an index that already has chunks. */
  reingest: boolean;
  /** The run fails: the embed step is retried and the write to the index fails. */
  fails: boolean;
}

/** A revision that reached the index (a successful upsert). */
interface IndexWrite {
  docId: string;
  label: string;
  atMs: number;
}

/** What the runs left in the index. */
export interface Ingestion {
  writes: IndexWrite[];
}

const DAY = 86_400_000;
const HOUR = 3_600_000;

/** The runs of the sample: day 0 (v1), day 2 (v2 of two documents) and day 4 (v3 of one, failed). */
const RUNS: readonly RunPlan[] = [
  {
    id: "kb-ingest-001",
    startMs: 6 * HOUR,
    changed: new Map(CORPUS.map((d) => [d.id, d.versions[0]?.label ?? "v1"])),
    reingest: false,
    fails: false,
  },
  {
    id: "kb-ingest-002",
    startMs: 2 * DAY + 6.5 * HOUR,
    changed: new Map([
      ["politicas/vacaciones", "v2"],
      ["it/soporte-incidencias", "v2"],
    ]),
    reingest: true,
    fails: false,
  },
  {
    id: "kb-ingest-003",
    startMs: 4 * DAY + 7 * HOUR,
    changed: new Map([["politicas/seguridad-informacion", "v3"]]),
    reingest: true,
    fails: true,
  },
];

/** Keys that identify the document and its revision on every ingestion span. */
function sourceAttrs(doc: CorpusDoc, version: DocVersion): Attrs {
  return {
    "ctxflow.source_id": doc.id,
    "ctxflow.source_title": doc.title,
    "ctxflow.source_version": version.label,
    "ctxflow.source_hash": sourceHash(doc, version),
    "ctxflow.embed_model": EMBED_MODEL,
    "ctxflow.chunker_version": CHUNKER,
    "ctxflow.id_mode": "deterministic",
  };
}

function chunkAttrs(doc: CorpusDoc, version: DocVersion): Attrs {
  return {
    "ctxflow.chunks.ids": version.chunks.map((_, i) => chunkId(doc, i)),
    "ctxflow.chunks.text_hashes": version.chunks.map(textHash),
    "ctxflow.chunks.count": version.chunks.length,
  };
}

/** One step of a document, a child of the document span. */
interface StepInput {
  op: "parse" | "chunk" | "embed" | "upsert";
  startMs: number;
  endMs: number;
  attempt?: number;
  failure?: { type: string; message: string };
}

function stepSpan(
  base: Pick<SampleSpan, "traceId" | "parentSpanId">,
  rng: Rng,
  doc: CorpusDoc,
  version: DocVersion,
  step: StepInput,
): SampleSpan {
  const lists = step.op === "parse" ? {} : chunkAttrs(doc, version);
  return {
    ...base,
    service: SERVICE,
    spanId: rng.hex(16),
    name: `ingest.${step.op}`,
    kind: KIND.internal,
    startMs: step.startMs,
    endMs: step.endMs,
    attrs: {
      "ctxflow.ingest.operation": step.op,
      "ctxflow.step.name": step.op,
      "ctxflow.step.attempt": step.attempt,
      "ctxflow.parse.chars":
        step.op === "parse" ? version.chunks.join(" ").length + 40 : undefined,
      ...sourceAttrs(doc, version),
      ...lists,
    },
    ...(step.failure === undefined
      ? {}
      : { error: step.failure.message, exception: step.failure }),
  };
}

/** The step sequence of a changed document and where it ends; a failing run retries embed and loses the upsert. */
function documentSteps(
  fails: boolean,
  startMs: number,
): { steps: StepInput[]; endMs: number } {
  const failure = (type: string, message: string) => ({ type, message });
  let t = startMs;
  const next = (ms: number): [number, number] => {
    const from = t;
    t += ms;
    return [from, t];
  };
  const [pa, pb] = next(320);
  const [ca, cb] = next(85);
  const steps: StepInput[] = [
    { op: "parse", startMs: pa, endMs: pb },
    { op: "chunk", startMs: ca, endMs: cb },
  ];
  if (fails) {
    const [ea, eb] = next(5200);
    steps.push({
      op: "embed",
      startMs: ea,
      endMs: eb,
      attempt: 1,
      failure: failure(
        "EmbeddingTimeout",
        "embedding service timed out after 5 s (429 rate limited)",
      ),
    });
    t += 1500;
    const [ra, rb] = next(640);
    steps.push({ op: "embed", startMs: ra, endMs: rb, attempt: 2 });
    const [ua, ub] = next(900);
    steps.push({
      op: "upsert",
      startMs: ua,
      endMs: ub,
      attempt: 1,
      failure: failure(
        "VectorStoreError",
        "vector store connection reset while writing chunks",
      ),
    });
  } else {
    const [ea, eb] = next(610);
    const [ua, ub] = next(240);
    steps.push(
      { op: "embed", startMs: ea, endMs: eb },
      { op: "upsert", startMs: ua, endMs: ub },
    );
  }
  return { steps, endMs: t };
}

/** The spans of one document in a run, and the time it ends. */
function documentSpans(
  run: RunPlan,
  base: Pick<SampleSpan, "traceId" | "parentSpanId">,
  rng: Rng,
  doc: CorpusDoc,
  startMs: number,
  out: SampleSpan[],
  index: Ingestion,
): number {
  const label = run.changed.get(doc.id);
  const documentId = rng.hex(16);
  const common = { ...base, service: SERVICE, kind: KIND.internal };
  if (label === undefined) {
    const current = currentVersion(doc, index, startMs);
    const endMs = startMs + 40;
    out.push({
      ...common,
      spanId: documentId,
      name: "ingest.document",
      startMs,
      endMs,
      attrs: {
        "ctxflow.ingest.operation": "document",
        "ctxflow.ingest.skipped": true,
        "ctxflow.ingest.skip_reason": "unchanged",
        "ctxflow.pipeline.id": run.id,
        "ctxflow.pipeline.name": PIPELINE,
        ...sourceAttrs(doc, current),
      },
    });
    return endMs;
  }
  const version = versionOf(doc, label);
  const { steps, endMs } = documentSteps(run.fails, startMs);
  const children = steps.map((s) =>
    stepSpan(
      { traceId: base.traceId, parentSpanId: documentId },
      rng,
      doc,
      version,
      s,
    ),
  );
  for (const child of children) {
    child.attrs["ctxflow.pipeline.id"] = run.id;
    child.attrs["ctxflow.pipeline.name"] = PIPELINE;
  }
  const lost = steps.some((s) => s.op === "upsert" && s.failure !== undefined);
  out.push(
    {
      ...common,
      spanId: documentId,
      name: "ingest.document",
      startMs,
      endMs,
      attrs: {
        "ctxflow.ingest.operation": "document",
        "ctxflow.pipeline.id": run.id,
        "ctxflow.pipeline.name": PIPELINE,
        ...sourceAttrs(doc, version),
      },
      ...(lost ? { error: "document not written to the index" } : {}),
    },
    ...children,
  );
  const upsert = steps.find((s) => s.op === "upsert");
  if (!lost && upsert !== undefined) {
    index.writes.push({ docId: doc.id, label, atMs: upsert.endMs });
  }
  return endMs;
}

/** The revision of `doc` that the index held at `atMs` (the first one before any write). */
function currentVersion(
  doc: CorpusDoc,
  index: Ingestion,
  atMs: number,
): DocVersion {
  const written = index.writes.filter(
    (w) => w.docId === doc.id && w.atMs <= atMs,
  );
  const last = written[written.length - 1];
  return last === undefined
    ? (doc.versions[0] ?? versionOf(doc, "v1"))
    : versionOf(doc, last.label);
}

/** All the ingestion spans of the sample, and what reached the index. */
export function ingestionSpans(rng: Rng): {
  spans: SampleSpan[];
  index: Ingestion;
} {
  const spans: SampleSpan[] = [];
  const index: Ingestion = { writes: [] };
  for (const run of RUNS) {
    const traceId = rng.hex(32);
    const runId = rng.hex(16);
    const body: SampleSpan[] = [];
    let t = run.startMs + 200;
    for (const doc of CORPUS) {
      t = documentSpans(
        run,
        { traceId, parentSpanId: runId },
        rng,
        doc,
        t,
        body,
        index,
      );
      t += 60;
    }
    spans.push(
      {
        service: SERVICE,
        traceId,
        spanId: runId,
        name: "ingest.run",
        kind: KIND.internal,
        startMs: run.startMs,
        endMs: t + 100,
        attrs: {
          "ctxflow.ingest.operation": "run",
          "ctxflow.reingest": run.reingest,
          "ctxflow.id_mode": "deterministic",
          "ctxflow.pipeline.id": run.id,
          "ctxflow.pipeline.name": PIPELINE,
        },
        ...(run.fails ? { error: "1 document failed to reach the index" } : {}),
      },
      ...body,
    );
  }
  return { spans, index };
}

/** The revision of `doc` that is in the index at `atMs`: what a retrieval then returns. */
export function servedVersion(
  doc: CorpusDoc,
  index: Ingestion,
  atMs: number,
): DocVersion {
  return currentVersion(doc, index, atMs);
}
