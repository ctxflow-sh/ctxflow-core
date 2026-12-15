/**
 * Shape of a dialect: what the core knows about one external convention (OTel GenAI, OpenInference,
 * OpenLLMetry, Langfuse, OTel core). The knowledge has two parts, kept together in one file per dialect:
 *
 * 1. `content`: the attributes that carry content (prompts, answers, documents, query text, URLs).
 *    The ingest gate drops them, or splits them off, before the ledger.
 * 2. `compat`: the compatibility table. Rows that map a public attribute to a `ctxflow.*` attribute.
 *    It runs in the projection, after the ledger (`toCanonical`), so the ledger keeps what the client sent.
 *
 * The table is core code, not part of the public registry. An external attribute that has no row is ignored.
 */

/** What the ingest gate does with a content key: `drop` it, or keep only allow-listed scalar members (`filter`). */
export type ContentKind = "drop" | "filter";

/**
 * A content key pattern: dot separated segments, `*` is one segment. The key, or any sub-key of it, matches
 * (`input.value` also matches `input.value.mime_type`).
 */
interface ContentPattern {
  readonly pattern: string;
  /** `drop` when omitted. */
  readonly kind?: ContentKind;
  readonly brief: string;
}

/** A clause over one attribute of the same span. Every clause of a row must hold. */
export type Condition =
  | { readonly key: string; readonly equals: string }
  | { readonly key: string; readonly prefix: string }
  | { readonly key: string; readonly present: true }
  | { readonly key: string; readonly absent: true };

/**
 * What a row does with the source value. All of them are pure and give nothing (the row is skipped)
 * when the value does not fit.
 * - `copy`: the value as it is (any type);
 * - `enum`: a string value mapped to another; a key of `values` that ends in `*` is a prefix;
 * - `to_int`: a safe non-negative integer (a number, or text of digits);
 * - `json_text`: an object value (a JSON string, or a key-value list) as JSON text;
 * - `json_int`: the integer member `field` of a JSON object value (Langfuse `usage_details`);
 * - `strip_prefix`: the text after `prefix`, for a value that starts with it (the OpenInference runtime in the scope name);
 * - `const`: always `value`, whatever the source holds (the row says "this attribute is present");
 * - `join`: the source value, `separator`, and the value of the attribute `with` of the same span (text or integer);
 *   nothing when `with` is missing (the MCP pair id, `<session id>:<json-rpc id>`).
 */
export type Transform =
  | { readonly kind: "copy" }
  | { readonly kind: "enum"; readonly values: Readonly<Record<string, string>> }
  | { readonly kind: "to_int" }
  | { readonly kind: "json_text" }
  | { readonly kind: "json_int"; readonly field: string }
  | { readonly kind: "strip_prefix"; readonly prefix: string }
  | { readonly kind: "const"; readonly value: string }
  | {
      readonly kind: "join";
      readonly with: string;
      readonly separator: string;
    };

/**
 * Where a row reads its source from: the span attributes (default), the resource attributes, the scope name or the
 * span name. The span name is read only by a row that sits under a condition that says the span names its own
 * subject (Langfuse: the observation type is `tool` or `agent`).
 */
type CompatFrom = "span" | "resource" | "scope" | "name";

/**
 * One row of the compatibility table: a public attribute, optionally under conditions on the same span,
 * and the `ctxflow.*` attribute it gives.
 *
 * `source` is an attribute key, or the placeholder `scope.name` / `span.name` when `from` is `scope` / `name`. A key with one
 * `{i}` is a list: every match writes position `i` of the list `target` (missing positions stay empty).
 */
export interface CompatRow {
  readonly source: string;
  readonly from?: CompatFrom;
  readonly when?: readonly Condition[];
  readonly target: string;
  /** `copy` when omitted. */
  readonly transform?: Transform;
}

/** One external convention. */
export interface Dialect {
  readonly name: string;
  /** Version of the convention the content patterns and rows were checked against. */
  readonly version: string;
  /** Where that version is defined. */
  readonly spec: string;
  readonly content: readonly ContentPattern[];
  readonly compat: readonly CompatRow[];
}

/** Short builders of the table rows; the tables read as a list of "this key gives that key". */
export const when = {
  equals: (key: string, equals: string): Condition => ({ key, equals }),
  prefix: (key: string, prefix: string): Condition => ({ key, prefix }),
  present: (key: string): Condition => ({ key, present: true }),
  absent: (key: string): Condition => ({ key, absent: true }),
};
