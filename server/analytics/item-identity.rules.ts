/**
 * What makes two mentions the same item, for the provenance walk and the step graph: the same kind
 * and ref, and the same version key, where `''` (a version that cannot be told apart) stands for
 * every version of the artifact.
 */

/** An artifact version; `versionKey` `''` is the unknown version. */
export interface ItemVersion {
  kind: string;
  ref: string;
  versionKey: string;
}

/** Separator of the parts of a key (no part holds a NUL). */
export const KEY_SEP = "\0";

/** The identity of an artifact, whatever its version. */
export const artifactKeyOf = (v: Pick<ItemVersion, "kind" | "ref">): string =>
  `${v.kind}${KEY_SEP}${v.ref}`;

/** The identity of one version of an artifact. */
export const itemKeyOf = (v: ItemVersion): string =>
  `${artifactKeyOf(v)}${KEY_SEP}${v.versionKey}`;

/** True when the two versions can be the same: the same artifact and a version both name, or one that is unknown. */
export const sameVersion = (a: ItemVersion, b: ItemVersion): boolean =>
  a.kind === b.kind &&
  a.ref === b.ref &&
  (a.versionKey === "" || b.versionKey === "" || a.versionKey === b.versionKey);
