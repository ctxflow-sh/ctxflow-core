/**
 * Bounded natural keys: a long or hostile value is stored as a hash, so the indexes stay far below
 * the btree row limit.
 */
import { createHash } from "node:crypto";
import type { ArtifactRefDraft } from "./types";

/**
 * Longest natural key stored as is. A longer value (a service name, a user ref, a
 * conversation key, an item ref), or any value that starts with `sha256:`, is
 * stored as `sha256:<hex of its UTF-8>`:
 * deterministic, so the same value always maps to the same row, and it keeps the unique indexes
 * far below the btree row limit, so one hostile value cannot poison a chain.
 */
const MAX_KEY_LENGTH = 256;

const HASHED_PREFIX = "sha256:";

/** Also hashes a value that starts with `sha256:`, so a literal never collides with a hashed key. */
export function boundKey(value: string): string {
  return value.length <= MAX_KEY_LENGTH && !value.startsWith(HASHED_PREFIX)
    ? value
    : `${HASHED_PREFIX}${createHash("sha256").update(value, "utf8").digest("hex")}`;
}

/**
 * The artifact reference with every text that is part of an index bounded: the id (as
 * `span_artifact_ref` stores it), the kind (a client declares it) and the hash and label of the
 * version. A hash of a plain value that is a sha256 stays as it is.
 */
export function boundRef(r: ArtifactRefDraft): ArtifactRefDraft {
  return {
    ...r,
    kind: boundKey(r.kind),
    ref: boundKey(r.ref),
    ...(r.hash === undefined ? {} : { hash: boundKey(r.hash) }),
    ...(r.versionLabel === undefined
      ? {}
      : { versionLabel: boundKey(r.versionLabel) }),
  };
}
