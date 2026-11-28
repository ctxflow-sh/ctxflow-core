import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { z } from "zod";
import {
  evaluate,
  findRoot,
} from "../../server/normalize/usage-score/evaluate.ts";
import {
  extract,
  parseJsonKeepingIntegers,
} from "../../server/normalize/usage-score/extract.ts";
import {
  DEFAULT_THRESHOLD,
  METHOD,
  scoreItems,
} from "../../server/normalize/usage-score/score.ts";

/** Reads a conformance vector file synced from ctxflow-edge (`pnpm semconv:sync`). */
function load<T extends z.ZodType>(name: string, schema: T): z.infer<T> {
  const url = new URL(
    `../../server/semconv/conformance/${name}`,
    import.meta.url,
  );
  // Parsed like the core parses a JSON attribute: an integer literal is a bigint, a float a number.
  return schema.parse(parseJsonKeepingIntegers(readFileSync(url, "utf8")));
}

/** A number of the vector file: its integers are `bigint` (see `load`). */
const num = z.coerce.number();

const scoreFile = load(
  "usage-score.json",
  z.object({
    method: z.string(),
    default_threshold: num,
    cases: z.array(
      z.object({
        name: z.string(),
        answer: z.string(),
        threshold: num.optional(),
        items: z.array(z.object({ id: z.string(), text: z.string() })),
        expected: z.array(
          z.object({ id: z.string(), score: num, used: z.boolean() }),
        ),
      }),
    ),
  }),
);

const expectedTurn = z.object({
  parent_span_id: z.string(),
  chunk_ids: z.array(z.string()),
  scores: z.array(num),
  used_chunk_ids: z.array(z.string()),
  threshold: num,
  complete: z.boolean(),
  expected_retrievals: num,
  found_retrievals: num,
  session_id: z.string().nullable(),
  user_id: z.string().nullable(),
  turn: num.nullable(),
});

const turnsFile = load(
  "usage-turns.json",
  z.object({
    method: z.string(),
    default_threshold: num,
    cases: z.array(
      z.object({
        name: z.string(),
        spans: z.array(
          z.object({
            span_id: z.string(),
            parent_id: z.string(),
            name: z.string(),
            end_ns: z.coerce.bigint(),
            remote_parent: z.boolean().optional(),
            attributes: z.record(z.string(), z.unknown()),
          }),
        ),
        truncated: z.boolean().optional(),
        tool_results: z.boolean().optional(),
        threshold: num.optional(),
        expected: expectedTurn.nullable(),
      }),
    ),
  }),
);

const TRACE_ID = "0af7651916cd43dd8448eb211c80319c";

describe("usage-score.json: lexical-overlap-v1", () => {
  it("is the method and threshold the port implements", () => {
    expect(scoreFile.method).toBe(METHOD);
    expect(scoreFile.default_threshold).toBe(DEFAULT_THRESHOLD);
  });

  it.each(scoreFile.cases)("$name", (c) => {
    const got = scoreItems(
      c.answer,
      c.items,
      c.threshold ?? scoreFile.default_threshold,
    );
    expect(got).toEqual(c.expected);
  });
});

describe("usage-turns.json: turn evaluation", () => {
  it("is the method and threshold the port implements", () => {
    expect(turnsFile.method).toBe(METHOD);
    expect(turnsFile.default_threshold).toBe(DEFAULT_THRESHOLD);
  });

  // The cases that read the result of a retrieval tool are SDK-only (the core sees the retrieval
  // span of the tool server in the same trace and reads no tool result), like the collector.
  const cases = turnsFile.cases.filter(
    (c) =>
      !(c.tool_results === true && (c.expected?.chunk_ids.length ?? 0) > 0),
  );

  it.each(cases)("$name", (c) => {
    const records = c.spans.map((s) =>
      extract({
        spanId: s.span_id,
        parentId: s.parent_id,
        endNs: s.end_ns,
        name: s.name,
        remoteParent: s.remote_parent ?? false,
        attrs: s.attributes,
      }),
    );
    const usage = evaluate(
      TRACE_ID,
      records,
      findRoot(records),
      c.threshold ?? turnsFile.default_threshold,
      c.truncated ?? false,
    );
    if (c.expected === null) {
      expect(usage).toBeUndefined();
      return;
    }
    expect(usage).toBeDefined();
    expect({
      parent_span_id: usage?.parentSpanId,
      chunk_ids: usage?.items.map((i) => i.id),
      scores: usage?.items.map((i) => i.score),
      used_chunk_ids: usage?.items.filter((i) => i.used).map((i) => i.id),
      threshold: usage?.threshold,
      complete: usage?.complete,
      expected_retrievals: usage?.expectedRetrievals,
      found_retrievals: usage?.foundRetrievals,
      session_id: usage?.identity.sessionId ?? null,
      user_id: usage?.identity.userId ?? null,
      turn: usage?.identity.turn ?? null,
    }).toEqual(c.expected);
  });
});
