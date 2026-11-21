import { drizzle, type PostgresJsDatabase } from "drizzle-orm/postgres-js";
import postgres from "postgres";
import * as schema from "../db/schema";

let instance: PostgresJsDatabase<typeof schema> | undefined;

/** Shared Drizzle client, created on first use from `runtimeConfig.databaseUrl`. */
export function useDb(): PostgresJsDatabase<typeof schema> {
  instance ??= drizzle(postgres(useRuntimeConfig().databaseUrl), { schema });
  return instance;
}
