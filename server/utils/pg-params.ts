import type postgres from "postgres";

/** Postgres `unknown` type oid: the server infers the parameter type from the query, as for oid 0. */
const UNKNOWN_OID = 705;

type Client = postgres.Sql | postgres.TransactionSql;

/**
 * Wraps a postgres.js client so every string parameter of `unsafe` (what drizzle uses) is sent as
 * type `unknown`. postgres.js needs a Describe round trip before it runs a query whose parameter
 * types it does not know; with the types given it sends Parse/Bind/Execute at once, and queued
 * queries are pipelined. Values still travel as text, so the server decides their type exactly as
 * it does without the wrapper. Transactions (`begin`) are wrapped too.
 */
export function withServerTypedParams<S extends Client>(client: S): S {
  const wrap = <T extends Client>(target: T): T =>
    new Proxy(target, {
      get(obj, prop) {
        if (prop === "unsafe") {
          return (
            query: string,
            params?: readonly unknown[],
            options?: postgres.UnsafeQueryOptions,
          ) =>
            obj.unsafe(
              query,
              params?.map((p) =>
                typeof p === "string" ? obj.typed(p, UNKNOWN_OID) : p,
              ) as postgres.ParameterOrJSON<never>[] | undefined,
              options,
            );
        }
        if (prop === "begin" && "begin" in obj) {
          return (
            first: string | ((tx: postgres.TransactionSql) => unknown),
            second?: (tx: postgres.TransactionSql) => unknown,
          ) =>
            typeof first === "string" && second !== undefined
              ? obj.begin(first, (tx) => second(wrap(tx)))
              : obj.begin((tx) =>
                  typeof first === "function" ? first(wrap(tx)) : undefined,
                );
        }
        return Reflect.get(obj, prop, obj) as unknown;
      },
    });
  return wrap(client);
}
