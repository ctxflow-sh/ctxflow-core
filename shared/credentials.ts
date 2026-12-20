/** Programmatic credentials of the API: service keys (owned by an organization, for CI) and personal access tokens (owned by a user, for scripts). */

/** Roles a service key may carry (never `owner`). */
export const SERVICE_KEY_ROLES = ["viewer", "member", "admin"] as const;
export type ServiceKeyRole = (typeof SERVICE_KEY_ROLES)[number];

/** Largest expiry, in days, any service key can have: the bound of the request and of the plugin. */
export const SERVICE_KEY_MAX_DAYS_LIMIT = 36_500;

/** Longest life of a personal token, in days. */
export const PERSONAL_TOKEN_MAX_DAYS = 365;
