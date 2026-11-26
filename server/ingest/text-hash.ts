/**
 * Plain content hash of a retrieved document text (ADR-016): the same normalization and sha256 as
 * `normalize_text` and `plain_text_hash` of the ctxflow SDK (`text-hash.json` vectors). The ingest
 * takes the text off the span, so the hash is made here, before, and kept as a derived attribute.
 */
import { createHash } from "node:crypto";
import { DERIVED_HASH_PREFIX } from "../normalize/values";
import type { KeyValue } from "./otlp-schema";

/** Unicode `White_Space` as an explicit class (`\s` differs between regex engines). */
const WHITE_SPACE_RUN =
  /[\t-\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]+/g;

/** Unicode NFC, every run of Unicode whitespace as one space, trimmed. Case is kept. */
function normalizeText(text: string): string {
  return text
    .normalize("NFC")
    .replace(WHITE_SPACE_RUN, " ")
    .replace(/^ | $/g, "");
}

/** sha256 (hex) of the UTF-8 bytes of the normalized text; undefined when nothing is left. */
function plainTextHash(text: string): string | undefined {
  const normalized = normalizeText(text);
  if (normalized === "") return undefined;
  return createHash("sha256").update(normalized, "utf8").digest("hex");
}

/** Content attributes whose text hash the core derives: the documents a retrieval or a rerank returned. */
const HASHED_CONTENT_KEY =
  /^(?:retrieval\.documents|reranker\.output_documents)\.\d+\.document\.content$/;

/** The derived hash attributes of the content attributes of a span (those that have a string text). */
export function derivedHashes(content: readonly KeyValue[]): KeyValue[] {
  const out: KeyValue[] = [];
  for (const { key, value } of content) {
    if (!HASHED_CONTENT_KEY.test(key) || value?.stringValue === undefined)
      continue;
    const hash = plainTextHash(value.stringValue);
    if (hash !== undefined) {
      out.push({
        key: `${DERIVED_HASH_PREFIX}${key}`,
        value: { stringValue: hash },
      });
    }
  }
  return out;
}
