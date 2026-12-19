import type { RecordsWriteBody as RecordWrite } from "@/generated/api/types.gen";

/** The `version` query value of a write that declared no version. */
const NO_VERSION_KEY = "none";

/**
 * How each write of a page is named in the `version` query of the record page, in the order given:
 * its version when no other write of the page has it, else `<version|none>@<writtenAt>`.
 */
export function writeKeys(writes: readonly RecordWrite[]): string[] {
  const base = (w: RecordWrite): string => w.version ?? NO_VERSION_KEY;
  const counts = new Map<string, number>();
  for (const w of writes) counts.set(base(w), (counts.get(base(w)) ?? 0) + 1);
  return writes.map((w) =>
    counts.get(base(w)) === 1 ? base(w) : `${base(w)}@${w.writtenAt}`,
  );
}

/** The write of the page with that key; undefined when the key is null or not on the page. */
export function findWrite(
  writes: readonly RecordWrite[],
  key: string | null,
): RecordWrite | undefined {
  if (key === null) return undefined;
  return writes[writeKeys(writes).indexOf(key)];
}
