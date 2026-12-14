import type { OrgRole } from "#shared/access";

/** Who is calling and in which tenant: what services and the data layer take instead of a request. */
export interface TenantContext {
  userId: string;
  /** Active organization of the session: the tenant of every query. Never read from the client. */
  tenantId: string;
  /** Role of the user in `tenantId`, read from the same snapshot that authorized the request. */
  role: OrgRole;
}
