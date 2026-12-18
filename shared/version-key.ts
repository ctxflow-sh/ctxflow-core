/**
 * The key of a version in the series of its source: the declared version, else the
 * source hash. `unversioned` is what an observer sends when it knows no version, so it is no
 * version. The SQL that builds the series (`go/internal/analytics/queries.sql_sqlc.go`) applies the
 * same rule; this is the one TS side.
 */

/** The value an observer sends when it knows no version. */
export const NO_VERSION = "unversioned";

/** `version` as a declared value; null when empty or `unversioned`. */
export function declaredVersion(
  version: string | null | undefined,
): string | null {
  return version === undefined ||
    version === null ||
    version === "" ||
    version === NO_VERSION
    ? null
    : version;
}

/** The key of the version an event names: its declared version, else its hash; null when neither. */
export function versionKey(
  version: string | null | undefined,
  hash: string | null | undefined,
): string | null {
  return declaredVersion(version) ?? (hash ? hash : null);
}
