/** True when a Postgres error is a unique violation (code 23505), also when wrapped by Drizzle. */
export function isUniqueViolation(error: unknown): boolean {
  let current: unknown = error;
  while (typeof current === "object" && current !== null) {
    if ("code" in current && current.code === "23505") return true;
    current = "cause" in current ? current.cause : undefined;
  }
  return false;
}

/** The constraint of a unique violation (23505), also when wrapped; undefined for any other error. */
export function uniqueViolationConstraint(error: unknown): string | undefined {
  let current: unknown = error;
  while (typeof current === "object" && current !== null) {
    if ("code" in current && current.code === "23505") {
      return "constraint_name" in current &&
        typeof current.constraint_name === "string"
        ? current.constraint_name
        : undefined;
    }
    current = "cause" in current ? current.cause : undefined;
  }
  return undefined;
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
