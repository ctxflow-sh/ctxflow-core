/** Pure helpers of the adapters page: editor text, line diff and 422 errors with their lines. */
import { z } from "zod";
import {
  adapterDocumentSchema,
  unavailableReasonSchema,
  type AdapterDocument,
  type UnavailableReason,
} from "#shared/adapters";

/** Pretty JSON, the text the editor shows. */
export function pretty(doc: AdapterDocument): string {
  return JSON.stringify(doc, null, 2);
}

export type DiffKind = "same" | "add" | "del";
export interface DiffLine {
  kind: DiffKind;
  text: string;
}

/** Table of the longest common subsequence lengths of the suffixes of two line lists. */
function lcsTable(a: string[], b: string[]): (i: number, j: number) => number {
  const rows = Array.from({ length: a.length + 1 }, () =>
    new Array<number>(b.length + 1).fill(0),
  );
  const at = (i: number, j: number): number => rows[i]?.[j] ?? 0;
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      const row = rows[i];
      if (row === undefined) continue;
      row[j] =
        a[i] === b[j]
          ? at(i + 1, j + 1) + 1
          : Math.max(at(i + 1, j), at(i, j + 1));
    }
  }
  return at;
}

/** Line diff (longest common subsequence) between two texts. */
export function diffLines(before: string, after: string): DiffLine[] {
  const a = before.split("\n");
  const b = after.split("\n");
  const at = lcsTable(a, b);
  const out: DiffLine[] = [];
  let i = 0;
  let j = 0;
  while (i < a.length || j < b.length) {
    const equal = i < a.length && j < b.length && a[i] === b[j];
    const take =
      j < b.length && (i === a.length || at(i, j + 1) >= at(i + 1, j));
    if (equal) {
      out.push({ kind: "same", text: a[i] ?? "" });
      i++;
      j++;
    } else if (take) {
      out.push({ kind: "add", text: b[j] ?? "" });
      j++;
    } else {
      out.push({ kind: "del", text: a[i] ?? "" });
      i++;
    }
  }
  return out;
}

/**
 * Line (1-based) of a 422 error in the editor text: the line of the deepest key of its path that
 * the text holds. The server gives the path only (`/c1/ctxflow.source_id/regex`), no line.
 */
export function lineOfPath(text: string, path: string): number | null {
  const keys = path.split("/").filter((k) => k !== "");
  const lines = text.split("\n");
  let found: number | null = null;
  let from = 0;
  for (const key of keys) {
    const idx = lines.findIndex(
      (l, n) => n >= from && l.trimStart().startsWith(`"${key}"`),
    );
    if (idx === -1) break;
    found = idx + 1;
    from = idx;
  }
  return found;
}

export interface PathError {
  path: string;
  message: string;
  line: number | null;
}

/**
 * Splits `/a/b message` into path and message and finds its line in `text`. Identical errors
 * collapse into one: the `oneOf` of the schema reports the same mistake once per branch.
 */
export function parseErrors(errors: string[], text: string): PathError[] {
  return [...new Set(errors)].map((e) => {
    const space = e.indexOf(" ");
    const path = e.startsWith("/") && space > 0 ? e.slice(0, space) : "/";
    const message = space > 0 && path !== "/" ? e.slice(space + 1) : e;
    return { path, message, line: lineOfPath(text, path) };
  });
}

/** Message of a body that is not a JSON object, or null when `text` parses to one. */
export function parseDocument(
  text: string,
):
  | { document: AdapterDocument; error: null }
  | { document: null; error: string } {
  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch (e) {
    return {
      document: null,
      error: e instanceof Error ? e.message : "Not valid JSON",
    };
  }
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    return { document: null, error: "The document must be a JSON object" };
  }
  const parsed = adapterDocumentSchema.safeParse(value);
  return parsed.success
    ? { document: parsed.data, error: null }
    : { document: null, error: "The document must be a JSON object" };
}

/** Raw 32-byte Ed25519 public key (base64) of an SPKI PEM: the single-line form a worker pins. */
export function rawPublicKeyBase64(pem: string): string | null {
  const body = pem.replace(/-----[A-Z ]+-----/g, "").replace(/\s+/g, "");
  try {
    const der = atob(body);
    return der.length === 44 ? btoa(der.slice(12)) : null;
  } catch {
    return null;
  }
}

/** Body of a failed management request: Nitro puts `createError({ data })` under `data`. */
const errorBodySchema = z.object({
  data: z.object({ data: z.object({ errors: z.array(z.string()) }) }),
});

/** Reason of a 503 (`data.reason`): the adapter schema is unusable, or the deployment has no key; null otherwise. */
export function unavailableReason(error: unknown): UnavailableReason | null {
  const parsed = z
    .object({
      data: z.object({ data: z.object({ reason: unavailableReasonSchema }) }),
    })
    .safeParse(error);
  return parsed.success ? parsed.data.data.data.reason : null;
}

/** The `data.errors` strings (`<json pointer> <message>`) of a 422 from validate, save or publish. */
export function validationErrors(error: unknown): string[] {
  const parsed = errorBodySchema.safeParse(error);
  return parsed.success ? parsed.data.data.data.errors : [];
}
