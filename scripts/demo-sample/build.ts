// Builds the sample data of the demo agent: one OTLP/JSON `ExportTraceServiceRequest`, gzipped, at
// server/demo-agent/sample/demo.otlp.json.gz. The scenario is a support assistant (`trix`) of a
// fictional logistics company, and it is deterministic: a seeded generator, no wall clock. Times are
// milliseconds from the start of the fixture (1970-01-01T00:00:00Z); `loadSampleData`
// shifts them so that the data ends a few minutes before the load.
// Usage: node scripts/demo-sample/build.ts   (or `pnpm demo:sample`)
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { gzipSync } from "node:zlib";
import { conversationSpans } from "./conversations.ts";
import { createRng, toRequest } from "./otlp.ts";
import { ingestionSpans } from "./pipelines.ts";
import { trafficSpans } from "./traffic.ts";

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "../..");
const OUT = resolve(ROOT, "server/demo-agent/sample/demo.otlp.json.gz");
const SEED = 0x7e57ab1e;
/** The last day of the sample (day 0 is the first). */
const LAST_DAY = 6;

const semconv = readFileSync(resolve(ROOT, "server/semconv/VERSION"), "utf8")
  .split("\n")
  .find((line) => line.startsWith("semconv:"))
  ?.slice("semconv:".length)
  .trim();
if (semconv === undefined || semconv === "")
  throw new Error("server/semconv/VERSION has no semconv line");

const rng = createRng(SEED);
const ingestion = ingestionSpans(rng);
const spans = [
  ...ingestion.spans,
  ...conversationSpans(rng, ingestion.index),
  ...trafficSpans(rng, LAST_DAY),
];
const json = JSON.stringify(toRequest(spans, semconv));
mkdirSync(dirname(OUT), { recursive: true });
writeFileSync(OUT, gzipSync(json, { level: 9 }));
console.log(
  `demo-sample: ${spans.length} spans, ${(json.length / 1024).toFixed(0)} KB json, ${OUT}`,
);
