import { createHash, randomBytes, randomUUID } from "node:crypto";
import type postgres from "postgres";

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
    projectId: `prj-${id}`,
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
