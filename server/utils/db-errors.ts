/** True when a Postgres error is a unique violation (code 23505), also when wrapped by Drizzle. */
export function isUniqueViolation(error: unknown): boolean {
  let current: unknown = error;
  while (typeof current === "object" && current !== null) {
    if ("code" in current && current.code === "23505") return true;
    current = "cause" in current ? current.cause : undefined;
  }
  return false;
}

/** The last error of the `cause` chain (the driver's own error under Drizzle's wrapper). */
function innermost(error: unknown): unknown {
  let current: unknown = error;
  while (
    typeof current === "object" &&
    current !== null &&
    "cause" in current &&
    current.cause
  ) {
    current = current.cause;
  }
  return current;
}

/**
 * Name and Postgres code of the innermost error, never its message: Drizzle wraps a failed
 * query in a message that holds the SQL and its parameters (which here would be span payloads).
 */
export function describeError(error: unknown): string {
  const current = innermost(error);
  if (typeof current !== "object" || current === null) return "unknown";
  const name =
    "name" in current && typeof current.name === "string"
      ? current.name
      : "Error";
  const code =
    "code" in current && typeof current.code === "string"
      ? ` code=${current.code}`
      : "";
  return `${name}${code}`;
}

/** Postgres or driver code of the innermost error (`23505`, `ECONNRESET`...), if it has one. */
export function innermostCode(error: unknown): string | undefined {
  const current = innermost(error);
  return typeof current === "object" &&
    current !== null &&
    "code" in current &&
    typeof current.code === "string"
    ? current.code
    : undefined;
}

/**
 * True only for SQLSTATE classes 22 (data), 23 (integrity) and 54 (program limit): an allowlist, the
 * only errors that dead-letter an event. Any other error says nothing about the event and is rethrown.
 */
export function isDataError(error: unknown): boolean {
  const code = innermostCode(error);
  return code !== undefined && /^(22|23|54)/.test(code);
}

/**
 * True when the error is the `member_keep_owner` trigger (migration 0074) refusing a change that
 * would leave an organization without an owner: check violation 23514 of that constraint, also
 * when wrapped.
 */
export function isLastOwnerViolation(error: unknown): boolean {
  let current: unknown = error;
  while (typeof current === "object" && current !== null) {
    if (
      "code" in current &&
      current.code === "23514" &&
      "constraint_name" in current &&
      current.constraint_name === "member_keep_owner"
    ) {
      return true;
    }
    current = "cause" in current ? current.cause : undefined;
  }
  return false;
}
