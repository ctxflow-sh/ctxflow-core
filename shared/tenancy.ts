/** Default and bounds of `textRetentionDays`. */
export const DEFAULT_TEXT_RETENTION_DAYS = 30;
export const MAX_TEXT_RETENTION_DAYS = 3650;

/** Bounds of `ledgerRetentionDays`. */
export const MAX_LEDGER_RETENTION_DAYS = 3650;

/** Environments created with every project. */
export const DEFAULT_ENVIRONMENTS = [
  { name: "Development", slug: "dev" },
  { name: "Staging", slug: "staging" },
  { name: "Production", slug: "prod" },
] as const;
