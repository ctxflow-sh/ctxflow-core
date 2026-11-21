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
