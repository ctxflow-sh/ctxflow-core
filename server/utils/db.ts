import { drizzle, type PostgresJsDatabase } from "drizzle-orm/postgres-js";
import postgres from "postgres";
import * as schema from "../db/schema";
import { cloudflareBinding, isHyperdrive } from "./cloudflare-env";
import { withServerTypedParams } from "../db/pg-params";
import { isWorkers, onScopeEnd, perRequest } from "./request-scope";

/** Hyperdrive binding name (see `wrangler.jsonc`). */
const HYPERDRIVE_BINDING = "HYPERDRIVE";

/** `CTXFLOW_DATABASE_URL` (Node), read from the process environment; throws when unset. */
export function databaseUrl(env: NodeJS.ProcessEnv = process.env): string {
  const url = env.CTXFLOW_DATABASE_URL?.trim();
  if (!url)
    throw new Error(
      "CTXFLOW_DATABASE_URL is required (Postgres URL of the ctxflow_app role)",
    );
  return url;
}

/**
 * The postgres.js client: on Node a process pool from `CTXFLOW_DATABASE_URL`; on Workers a
 * small client per request on the Hyperdrive connection string (Cloudflare's recommended
 * settings: no type fetch, few connections), closed when the request scope ends.
 */
function createClient(): postgres.Sql {
  if (!isWorkers()) return postgres(databaseUrl());
  const client = withServerTypedParams(
    postgres(
      cloudflareBinding(HYPERDRIVE_BINDING, isHyperdrive).connectionString,
      { max: 5, fetch_types: false },
    ),
  );
  // A forced close (the scope ran out of time) must not wait for queries still in flight.
  onScopeEnd((forced) => client.end({ timeout: forced ? 0 : 2 }));
  return client;
}

/**
 * Drizzle client: shared on Node, one per request on Workers (see `request-scope.ts`; sockets
 * cannot cross requests there). Cheap to call repeatedly within a request.
 */
export const useDb: () => PostgresJsDatabase<typeof schema> = perRequest(() =>
  drizzle(createClient(), { schema }),
);
