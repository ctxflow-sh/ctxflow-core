/** Rules shared by the pages that keep their state in the URL query. */
import type { LocationQuery } from "vue-router";

/** The params of the range of a page: a preset, or a pair of bounds. */
export const RANGE_PARAMS = ["range", "from", "to"] as const;

/** The params of `query` that are one string; repeated and valueless ones are left out. */
export function stringParams(query: LocationQuery): Record<string, string> {
  return Object.fromEntries(
    Object.entries(query).flatMap(([k, v]) =>
      typeof v === "string" ? [[k, v]] : [],
    ),
  );
}

/** The `keys` that `read` has a value for, in their order. */
export function pickParams(
  keys: readonly string[],
  read: (key: string) => string | undefined,
): Record<string, string> {
  return Object.fromEntries(
    keys.flatMap((key) => {
      const value = read(key);
      return value === undefined ? [] : [[key, value]];
    }),
  );
}

/** `query` without the params that `omit` names. */
export function omitParams<Value>(
  query: Record<string, Value>,
  omit: (key: string) => boolean,
): Record<string, Value> {
  return Object.fromEntries(
    Object.entries(query).filter(([key]) => !omit(key)),
  );
}
