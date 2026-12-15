import type postgres from "postgres";

/** Postgres `unknown` type oid: the server infers the parameter type from the query, as for oid 0. */
const UNKNOWN_OID = 705;

type Client = postgres.Sql | postgres.TransactionSql;
/** The `unsafe(query, parameters, options)` overload that drizzle calls. */
type UnsafeArgs = [
  query: string,
  parameters?: postgres.ParameterOrJSON<never>[],
  options?: postgres.UnsafeQueryOptions,
];
type ScopeFn = (tx: postgres.TransactionSql) => unknown;

/**
 * Wraps a postgres.js client so every string parameter of `unsafe` (what drizzle uses) is sent as
 * type `unknown`. postgres.js needs a Describe round trip before it runs a query whose parameter
 * types it does not know; with the types given it sends Parse/Bind/Execute at once, and queued
 * queries are pipelined. Values still travel as text, so the server decides their type exactly as
 * it does without the wrapper. Transactions (`begin`) and savepoints are wrapped too.
 *
 * This relies on postgres.js internals (4.1.1, pinned in package.json): re-check the round trips
 * (see README, Round trips) and the wrapped methods when upgrading it.
 */
export function withServerTypedParams<S extends Client>(client: S): S {
  const wrap = <T extends Client>(target: T): T =>
    new Proxy(target, {
      get(obj, prop) {
        if (prop === "unsafe") {
          return (
            query: UnsafeArgs[0],
            params?: UnsafeArgs[1],
            options?: UnsafeArgs[2],
          ) =>
            obj.unsafe(
              query,
              params?.map((p) =>
                typeof p === "string" ? obj.typed(p, UNKNOWN_OID) : p,
              ),
              options,
            );
        }
        if ((prop === "begin" && "begin" in obj) || prop === "savepoint") {
          const method: unknown = Reflect.get(obj, prop, obj);
          if (typeof method !== "function") return method;
          // (cb) or (options | name, cb): the callback is the last argument.
          return (...args: unknown[]) => {
            const fn = args.at(-1);
            if (typeof fn !== "function") {
              throw new TypeError(
                `postgres wrapper: ${String(prop)} needs a callback`,
              );
            }
            const scoped: ScopeFn = (tx) => fn(wrap(tx));
            return Reflect.apply(method, obj, [...args.slice(0, -1), scoped]);
          };
        }
        return Reflect.get(obj, prop, obj) as unknown;
      },
    });
  return wrap(client);
}
