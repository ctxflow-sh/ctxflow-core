import { createHash, randomUUID } from "node:crypto";
import type postgres from "postgres";
import { ORG_ROLES, type OrgRole } from "../../shared/access";
import type { RunningServer } from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";

/** A credential of the API: a session cookie (`Cookie` header value) or a Bearer secret. */
export type Credential = { cookie: string } | { bearer: string };

/** The roles a service key can hold (never above its creator's). */
export const SERVICE_KEY_ROLES = ["viewer", "member", "admin"] as const;
export type ServiceKeyRole = (typeof SERVICE_KEY_ROLES)[number];

/** A secret minted through the API, with the id of its row. */
export interface MintedSecret {
  id: string;
  secret: string;
}

/** One organization of the world, with every credential a test may need. */
export interface WorldOrg {
  tenant: Tenant;
  /** Session `Cookie` header of one user per role. */
  cookies: Record<OrgRole, string>;
  /** User ids per role. */
  userIds: Record<OrgRole, string>;
  /** Service keys created by the owner, one per role they can hold. */
  serviceKeys: Record<ServiceKeyRole, MintedSecret>;
  /** Personal token of the owner. */
  personalToken: MintedSecret;
  /** Ingest key (`ctx_...`) of the environment: only for `POST /v1/traces`. */
  ingestKey: string;
}

/** Two organizations with no data in common. */
export interface World {
  A: WorldOrg;
  B: WorldOrg;
}

/** A named credential that can call the management API (everything but the ingest key). */
export interface NamedCredential {
  name: string;
  credential: Credential;
}

/** Every management credential of `org`: four cookies, three service keys, the personal token. */
export function apiCredentials(org: WorldOrg): NamedCredential[] {
  return [
    ...ORG_ROLES.map((role) => ({
      name: `cookie:${role}`,
      credential: { cookie: org.cookies[role] },
    })),
    ...SERVICE_KEY_ROLES.map((role) => ({
      name: `service-key:${role}`,
      credential: { bearer: org.serviceKeys[role].secret },
    })),
    {
      name: "personal-token:owner",
      credential: { bearer: org.personalToken.secret },
    },
  ];
}

/** {@link apiCredentials} plus the ingest key, for tables of which credential may do what. */
export function allCredentials(org: WorldOrg): NamedCredential[] {
  return [
    ...apiCredentials(org),
    { name: "ingest-key", credential: { bearer: org.ingestKey } },
  ];
}

/** Result of {@link api}. `body` is the parsed JSON, the raw text when the response is not JSON, or `null` when it has none. */
export interface ApiResponse {
  status: number;
  body: unknown;
  headers: Headers;
}

/**
 * One request to the API with a cookie or a Bearer credential. A cookie mutation carries the
 * `Origin` the CSRF middleware expects; a Bearer request carries neither cookie nor `Origin`.
 */
export async function api(
  server: Pick<RunningServer, "baseUrl">,
  credential: Credential,
  method: "GET" | "POST" | "PUT" | "PATCH" | "DELETE",
  path: string,
  body?: unknown,
): Promise<ApiResponse> {
  const headers: Record<string, string> =
    "cookie" in credential
      ? { cookie: credential.cookie, origin: server.baseUrl }
      : { authorization: `Bearer ${credential.bearer}` };
  if (body !== undefined) headers["content-type"] = "application/json";
  const res = await fetch(`${server.baseUrl}${path}`, {
    method,
    headers,
    ...(body === undefined ? {} : { body: JSON.stringify(body) }),
  });
  const text = await res.text();
  const isJson = (res.headers.get("content-type") ?? "").includes("json");
  return {
    status: res.status,
    body: text === "" ? null : isJson ? (JSON.parse(text) as unknown) : text,
    headers: res.headers,
  };
}

function isMinted(value: unknown): value is MintedSecret {
  return (
    typeof value === "object" &&
    value !== null &&
    "id" in value &&
    typeof value.id === "string" &&
    "secret" in value &&
    typeof value.secret === "string"
  );
}

async function mint(
  server: RunningServer,
  cookie: string,
  path: string,
  body: unknown,
): Promise<MintedSecret> {
  const res = await api(server, { cookie }, "POST", path, body);
  if (res.status !== 200 || !isMinted(res.body)) {
    throw new Error(`POST ${path} -> ${res.status}`);
  }
  return { id: res.body.id, secret: res.body.secret };
}

async function seedOrg(
  admin: postgres.Sql,
  server: RunningServer,
  label: string,
): Promise<WorldOrg> {
  const tenant = await seedTenant(admin, label);
  const seedRole = async (
    role: OrgRole,
  ): Promise<{ cookie: string; userId: string }> => {
    const email = `${role}-${randomUUID()}@example.test`;
    const cookie = await seedSession(admin, tenant, undefined, role, email);
    const [user] = await admin<
      { id: string }[]
    >`select id from "user" where email = ${email}`;
    if (user === undefined) throw new Error(`user of ${role} not seeded`);
    return { cookie, userId: user.id };
  };
  const owner = await seedRole("owner");
  const users = {
    owner,
    admin: await seedRole("admin"),
    member: await seedRole("member"),
    viewer: await seedRole("viewer"),
  };
  const mintKey = (role: ServiceKeyRole): Promise<MintedSecret> =>
    mint(server, owner.cookie, "/api/v1/organization/service-keys", {
      name: `world-${role}`,
      role,
    });
  const serviceKeys = {
    viewer: await mintKey("viewer"),
    member: await mintKey("member"),
    admin: await mintKey("admin"),
  };
  const personalToken = await mint(
    server,
    owner.cookie,
    "/api/v1/account/personal-tokens",
    { name: "world", expiresInDays: 30 },
  );
  return {
    tenant,
    cookies: {
      owner: users.owner.cookie,
      admin: users.admin.cookie,
      member: users.member.cookie,
      viewer: users.viewer.cookie,
    },
    userIds: {
      owner: users.owner.userId,
      admin: users.admin.userId,
      member: users.member.userId,
      viewer: users.viewer.userId,
    },
    serviceKeys,
    personalToken,
    ingestKey: tenant.secret,
  };
}

/**
 * Seeds organizations A and B. Identities, the project, the environment and the ingest key are
 * inserted by SQL (`seed.ts`); service keys and personal tokens are minted through the API, as the
 * owner, because only the API can mint them.
 */
export async function seedWorld(
  admin: postgres.Sql,
  server: RunningServer,
): Promise<World> {
  return {
    A: await seedOrg(admin, server, "world-a"),
    B: await seedOrg(admin, server, "world-b"),
  };
}

/** Columns that hold the owner organization of a row, in the tables that have them. */
const TENANT_COLUMNS = ["tenant_id", "organization_id", "reference_id"];

/**
 * Columns left out of the digest because a plain read changes them:
 * - `apikey`: the request counters of a Bearer key (`request_count`, `rate_window_start`,
 *   `rate_prev_count`, `last_request`, `remaining`) and `updated_at`;
 * - `api_key.last_used_at`;
 * - `session`: `updated_at` and `expires_at` (a read can renew the session), `ip_address` and
 *   `user_agent` (set on renewal). A removed or moved session still changes the digest (row set,
 *   `active_organization_id`).
 */
const VOLATILE_COLUMNS: Record<string, string[]> = {
  apikey: [
    "request_count",
    "rate_window_start",
    "rate_prev_count",
    "last_request",
    "remaining",
    "updated_at",
  ],
  api_key: ["last_used_at"],
  session: ["updated_at", "expires_at", "ip_address", "user_agent"],
};

/** Table key of the personal tokens of the organization (`apikey` rows of its users). */
export const PERSONAL_TOKENS = "apikey.personal";

/** The digest of the rows of one tenant, per table (only tables with at least one row). */
export type TenantSnapshot = Record<string, string>;

/**
 * A stable digest of every row of the tenant, per table, read as the superuser. Rows are ordered by
 * their JSON form and hashed, so two snapshots are equal exactly when no row changed. Two groups:
 * - rows keyed by the tenant: every table in `information_schema` with a `tenant_id`,
 *   `organization_id` or `reference_id` column, plus `organization` (keyed by `id`);
 * - rows owned through the organization's users: `user` (the members), `session` and `account`
 *   (`user_id` of a member), and the personal tokens ({@link PERSONAL_TOKENS}: `apikey` rows with
 *   `config_id = 'personal'` whose `metadata.organizationId` is the tenant).
 *
 * A user who is a member of both A and B appears in both snapshots. See {@link VOLATILE_COLUMNS}
 * for the columns that are left out.
 */
export async function snapshotTenant(
  sql: postgres.Sql,
  tenantId: string,
): Promise<TenantSnapshot> {
  const found = await sql<{ table_name: string; column_name: string }[]>`
    select c.table_name, c.column_name
    from information_schema.columns c
    join information_schema.tables t
      on t.table_schema = c.table_schema and t.table_name = c.table_name
    where c.table_schema = 'public' and t.table_type = 'BASE TABLE'
      and c.column_name = any(${TENANT_COLUMNS})
    order by c.table_name, c.column_name`;
  const keys = new Map<string, string>(
    found.map((f) => [f.table_name, f.column_name]),
  );
  keys.set("organization", "id");
  const members = sql`(select user_id from member where organization_id = ${tenantId})`;
  const groups: {
    name: string;
    table: string;
    where: postgres.PendingQuery<postgres.Row[]>;
  }[] = [
    ...[...keys].map(([table, column]) => ({
      name: table,
      table,
      where:
        // the tenant-keyed `apikey` rows are the service keys: the personal tokens have their own entry
        table === "apikey"
          ? sql`r.${sql(column)} = ${tenantId} and r.config_id <> 'personal'`
          : sql`r.${sql(column)} = ${tenantId}`,
    })),
    { name: "user", table: "user", where: sql`r.id in ${members}` },
    { name: "session", table: "session", where: sql`r.user_id in ${members}` },
    { name: "account", table: "account", where: sql`r.user_id in ${members}` },
    {
      name: PERSONAL_TOKENS,
      table: "apikey",
      where: sql`r.config_id = 'personal' and r.metadata::jsonb ->> 'organizationId' = ${tenantId}`,
    },
  ];
  const snapshot: TenantSnapshot = {};
  for (const group of groups.sort((a, b) => a.name.localeCompare(b.name))) {
    const excluded = VOLATILE_COLUMNS[group.table] ?? [];
    const rows = await sql<{ doc: string }[]>`
      select (to_jsonb(r) - ${excluded}::text[])::text as doc
      from ${sql(group.table)} r
      where ${group.where}
      order by 1`;
    if (rows.length === 0) continue;
    snapshot[group.name] = createHash("sha256")
      .update(rows.map((r) => r.doc).join("\n"))
      .digest("hex");
  }
  return snapshot;
}
