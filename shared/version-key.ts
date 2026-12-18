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
