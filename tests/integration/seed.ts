import { createHash, createHmac, randomBytes, randomUUID } from "node:crypto";
import type postgres from "postgres";
import type { OrgRole } from "../../shared/access";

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
  return tenant;
}

/** Secret of the server under test (`startServer`), which signs the session cookie. */
export const AUTH_SECRET = "integration-test-secret-0123456789abcdef";

/**
 * Inserts a member of the tenant (an owner unless `role` says otherwise, with a random verified `email` unless given) with a live session (as the superuser) and returns the `Cookie`
 * header of that session: the token signed as Better Auth signs it (HMAC-SHA256, base64).
 */
export async function seedSession(
  admin: postgres.Sql,
  tenant: Tenant,
  authSecret: string = AUTH_SECRET,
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
  return `better-auth.session_token=${encodeURIComponent(`${token}.${signature}`)}`;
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

/** A signed-in user who belongs to no organization yet (an invitee), with their session cookie. */
export async function seedUser(
  admin: postgres.Sql,
  authSecret: string = AUTH_SECRET,
): Promise<{ cookie: string; userId: string; email: string }> {
  const id = randomUUID();
  const token = randomBytes(24).toString("base64url");
  const userId = `usr-${id}`;
  const email = `it-${id}@example.test`;
  await admin`insert into "user" (id, name, email, email_verified) values (${userId}, 'it', ${email}, true)`;
  await admin`insert into session (id, expires_at, token, updated_at, user_id) values (${`ses-${id}`}, now() + interval '1 day', ${token}, now(), ${userId})`;
  const signature = createHmac("sha256", authSecret)
    .update(token)
    .digest("base64");
  return {
    cookie: `better-auth.session_token=${encodeURIComponent(`${token}.${signature}`)}`,
    userId,
    email,
  };
}
