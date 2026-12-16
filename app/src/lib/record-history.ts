import type { RecordWrite } from "#shared/record-detail";

/** The `version` query value of a write that declared no version. */
const NO_VERSION_KEY = "none";

/** How a write is named in the `version` query of the record page: its version, else {@link NO_VERSION_KEY}. */
export function writeKey(write: RecordWrite): string {
  return write.version ?? NO_VERSION_KEY;
}

/** The newest write of the page with that key (the page lists newest first); undefined when it is not on the page. */
export function findWrite(
  writes: readonly RecordWrite[],
  key: string | null,
): RecordWrite | undefined {
  return key === null ? undefined : writes.find((w) => writeKey(w) === key);
}
