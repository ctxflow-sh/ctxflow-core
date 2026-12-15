import { sql } from "drizzle-orm";
import { useDb } from "./db";

/** Privileges of the role the app connects as: the two attributes that switch row-level security off. */
export interface DbRolePrivileges {
  name: string;
  superuser: boolean;
  bypassRls: boolean;
}

/** Reads `rolsuper` and `rolbypassrls` of `current_user` from `pg_roles`; null when the role is not listed. */
export async function currentDbRole(): Promise<DbRolePrivileges | null> {
  const [row] = await useDb().execute<{
    name: string;
    rolsuper: boolean;
    rolbypassrls: boolean;
  }>(
    sql`select rolname as name, rolsuper, rolbypassrls from pg_roles where rolname = current_user`,
  );
  return row
    ? { name: row.name, superuser: row.rolsuper, bypassRls: row.rolbypassrls }
    : null;
}
