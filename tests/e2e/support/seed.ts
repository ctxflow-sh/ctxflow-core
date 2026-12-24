import { createHash, createHmac, randomBytes, randomUUID } from "node:crypto";
import type postgres from "postgres";
import type { OrgRole } from "../../../shared/access";

/** Key in the documented format `ctx_<8 hex>_<43 base64url>`; the store keeps the SHA-256 hex. */
function newApiKey(): { secret: string; prefix: string; hash: string } {
  const prefix = `ctx_${randomBytes(4).toString("hex")}`;
  const secret = `${prefix}_${randomBytes(32).toString("base64url")}`;
  return {
    secret,
    prefix,
    hash: createHash("sha256").update(secret).digest("hex"),
  };
}

/** One tenant with a project, an environment and an active API key. */
export interface Tenant {
  tenantId: string;
  projectId: string;
  environmentId: string;
  keyId: string;
  secret: string;
}

/** Inserts a tenant as the superuser (bypasses RLS). Ids are unique per call. */
export async function seedTenant(
  admin: postgres.Sql,
  label: string,
): Promise<Tenant> {
  const id = `${label}-${randomUUID()}`;
  const tenant: Tenant = {
    tenantId: `org-${id}`,
    // A UUID, as the app creates them: the project page rejects any other id.
    projectId: randomUUID(),
    environmentId: `env-${id}`,
    keyId: `key-${id}`,
    secret: "",
  };
  const key = newApiKey();
  tenant.secret = key.secret;
  await admin`insert into organization (id, name, slug, created_at) values (${tenant.tenantId}, ${label}, ${tenant.tenantId}, now())`;
  await admin`insert into project (id, tenant_id, name, slug) values (${tenant.projectId}, ${tenant.tenantId}, ${label}, ${label})`;
  await admin`insert into environment (id, tenant_id, project_id, name, slug) values (${tenant.environmentId}, ${tenant.tenantId}, ${tenant.projectId}, 'prod', 'prod')`;
  await admin`insert into api_key (id, tenant_id, project_id, environment_id, name, prefix, hash) values (${tenant.keyId}, ${tenant.tenantId}, ${tenant.projectId}, ${tenant.environmentId}, 'it', ${key.prefix}, ${key.hash})`;
  await seedScoreFields(admin, tenant);
  return tenant;
}

/** The fields a project scores on by default, as a project created in the app has them. */
const DEFAULT_SCORE_FIELDS = [
  ["rating", "like", "Was the answer good?"],
  ["correctness", "number", "Is the answer true?"],
  ["groundedness", "number", "Does the context support the answer?"],
  ["notes", "text", "Anything the team should know"],
] as const;

/** Inserts the default score fields of the project of `tenant`. */
async function seedScoreFields(
  admin: postgres.Sql,
  tenant: Tenant,
): Promise<void> {
  for (const [position, field] of DEFAULT_SCORE_FIELDS.entries()) {
    const [name, valueType, description] = field;
    await admin`insert into score_config (id, tenant_id, project_id, name, value_type, description, position) values (${randomUUID()}, ${tenant.tenantId}, ${tenant.projectId}, ${name}, ${valueType}, ${description}, ${position})`;
  }
}

/**
 * Inserts a member of the tenant (an owner unless `role` says otherwise, with a random verified `email` unless given) with a live session (as the superuser) and returns the `Cookie`
 * header of that session: the token signed as the server signs it (HMAC-SHA256, base64).
 */
export async function seedSession(
  admin: postgres.Sql,
  tenant: Tenant,
  authSecret: string,
  role: OrgRole = "owner",
  email: string = `it-${randomUUID()}@example.test`,
): Promise<string> {
  const id = randomUUID();
  const token = randomBytes(24).toString("base64url");
  // A given `email` is reused when its user exists, so one user can be a member of several tenants.
  const [user] = await admin<
    { id: string }[]
  >`insert into "user" (id, name, email, email_verified) values (${`usr-${id}`}, 'it', ${email}, true)
    on conflict (email) do update set email_verified = true returning id`;
  const userId = user?.id ?? `usr-${id}`;
  await admin`insert into member (id, organization_id, user_id, role, created_at) values (${`mem-${id}`}, ${tenant.tenantId}, ${userId}, ${role}, now())`;
  await admin`insert into session (id, expires_at, token, updated_at, user_id, active_organization_id) values (${`ses-${id}`}, now() + interval '1 day', ${token}, now(), ${userId}, ${tenant.tenantId})`;
  const signature = createHmac("sha256", authSecret)
    .update(token)
    .digest("base64");
  return `ctxflow.session_token=${encodeURIComponent(`${token}.${signature}`)}`;
}

/** Adds a second environment, with its own active API key, to the project of `tenant`. */
export async function seedEnvironment(
  admin: postgres.Sql,
  tenant: Tenant,
  label: string,
): Promise<Tenant> {
  const id = `${label}-${randomUUID()}`;
  const key = newApiKey();
  const env: Tenant = {
    ...tenant,
    environmentId: `env-${id}`,
    keyId: `key-${id}`,
    secret: key.secret,
  };
  await admin`insert into environment (id, tenant_id, project_id, name, slug) values (${env.environmentId}, ${tenant.tenantId}, ${tenant.projectId}, ${label}, ${label})`;
  await admin`insert into api_key (id, tenant_id, project_id, environment_id, name, prefix, hash) values (${env.keyId}, ${tenant.tenantId}, ${tenant.projectId}, ${env.environmentId}, 'it', ${key.prefix}, ${key.hash})`;
  return env;
}

/** Puts `spans` in the usage counter of the current UTC month of `tenant`. */
export async function seedUsage(
  admin: postgres.Sql,
  tenant: Tenant,
  spans: number,
): Promise<void> {
  await admin`insert into usage_counter (tenant_id, project_id, environment_id, month, spans)
    values (${tenant.tenantId}, ${tenant.projectId}, ${tenant.environmentId},
            date_trunc('month', now() at time zone 'utc')::date, ${spans})`;
}
