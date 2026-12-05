import { MAX_LEDGER_RETENTION_DAYS } from "#shared/tenancy";

/**
 * Ledger retention of a new environment, in days (ADR-021): `CTXFLOW_LEDGER_RETENTION_DAYS`
 * (read from the process environment at request time), null (keep forever) when unset or empty. A
 * value that is not an integer from 1 to 3650 stops the request instead of silently keeping the
 * data forever.
 */
export function defaultLedgerRetentionDays(
  env: NodeJS.ProcessEnv = process.env,
): number | null {
  const value = env.CTXFLOW_LEDGER_RETENTION_DAYS?.trim();
  if (value === undefined || value === "") return null;
  const days = Number(value);
  if (!Number.isInteger(days) || days < 1 || days > MAX_LEDGER_RETENTION_DAYS) {
    throw new Error(
      `CTXFLOW_LEDGER_RETENTION_DAYS must be an integer from 1 to ${MAX_LEDGER_RETENTION_DAYS}`,
    );
  }
  return days;
}
