/**
 * Prints a refusal of a start-up check as `[ctxflow] <message>` and ends the process with code 1.
 * Nitro does not show the message of an error thrown by a plugin, so the plugins that refuse to
 * start call this instead of throwing. `fallback` is the text for a thrown value that is not an Error.
 */
export function exitOnStartupError(error: unknown, fallback: string): never {
  console.error(
    `[ctxflow] ${error instanceof Error ? error.message : fallback}`,
  );
  process.exit(1);
}
