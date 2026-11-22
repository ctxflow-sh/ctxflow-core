/** True when a Postgres error is a unique violation (code 23505), also when wrapped by Drizzle. */
export function isUniqueViolation(error: unknown): boolean {
  let current: unknown = error;
  while (typeof current === "object" && current !== null) {
    if ("code" in current && current.code === "23505") return true;
    current = "cause" in current ? current.cause : undefined;
  }
  return false;
}

/**
 * Name and Postgres code of the innermost error, never its message: Drizzle wraps a failed
 * query in a message that holds the SQL and its parameters (which here would be span payloads).
 */
export function describeError(error: unknown): string {
  let current: unknown = error;
  while (
    typeof current === "object" &&
    current !== null &&
    "cause" in current &&
    current.cause
  ) {
    current = current.cause;
  }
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
function innermostCode(error: unknown): string | undefined {
  let current: unknown = error;
  while (
    typeof current === "object" &&
    current !== null &&
    "cause" in current &&
    current.cause
  ) {
    current = current.cause;
  }
  return typeof current === "object" &&
    current !== null &&
    "code" in current &&
    typeof current.code === "string"
    ? current.code
    : undefined;
}

/**
 * True only for failures caused by the data being written: SQLSTATE class 22 (data exception),
 * 23 (integrity constraint violation) or 54 (program limit exceeded). This is an allowlist: the
 * normalizer dead-letters an event only for these. Anything else (no code, so a bug in our code
 * or a driver error; 42xxx privilege or syntax; 57014 statement timeout or cancel; 08xxx
 * connection; 40xxx serialization or deadlock; 53xxx and 55xxx resources and state...) says
 * nothing about the event and is rethrown, so the chain backs off and no event is skipped.
 */
export function isDataError(error: unknown): boolean {
  const code = innermostCode(error);
  return code !== undefined && /^(22|23|54)/.test(code);
}
