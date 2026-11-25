import { describeError } from "./utils/db-errors";
import { runtimeEnv } from "./utils/cloudflare-env";
import { isWorkers } from "./utils/request-scope";

export type LogLevel = "debug" | "info" | "warn" | "error";

/** Structured fields of a log line: ids, counts, names. Never content or secrets. */
export type LogFields = Record<
  string,
  string | number | boolean | null | undefined
>;

/** Production logs are one JSON object per line; everything else stays human-readable. */
function jsonMode(): boolean {
  return runtimeEnv().NODE_ENV === "production";
}

/**
 * Stack frames of an error without its message: Drizzle messages hold the SQL parameters (here
 * span payloads), so only the frames are logged next to `describeError` (name and code).
 */
function frames(error: unknown): string | undefined {
  if (!(error instanceof Error) || error.stack === undefined) return undefined;
  const lines = error.stack
    .split("\n")
    .filter((line) => line.trimStart().startsWith("at "));
  return lines.length > 0 ? lines.join("\n") : undefined;
}

/**
 * Writes one log line: JSON `{time, level, msg, ...fields, error?, stack?}` in production,
 * `[level] msg key=value` otherwise. `error` adds its name, code and stack frames, never its
 * message.
 */
export function logLine(
  level: LogLevel,
  msg: string,
  fields: LogFields = {},
  error?: unknown,
): void {
  const detail =
    error === undefined
      ? {}
      : { error: describeError(error), stack: frames(error) };
  if (jsonMode()) {
    const toStderr = level === "warn" || level === "error";
    if (isWorkers()) {
      // Workers has no process streams: Workers Logs stamps each line, indexes the fields of a
      // logged object and takes the level from the console method. No `time` of our own: the
      // clock is frozen at 1970 in the global scope, where the startup lines are written.
      console[level]({ level, msg, ...fields, ...detail });
      return;
    }
    const line = {
      time: new Date().toISOString(),
      level,
      msg,
      ...fields,
      ...detail,
    };
    // Written to the stream, not through `console`, which the error plugin filters.
    (toStderr ? process.stderr : process.stdout).write(
      `${JSON.stringify(line)}\n`,
    );
    return;
  }
  const pairs = Object.entries({ ...fields, error: detail.error })
    .filter(([, value]) => value !== undefined)
    .map(([key, value]) => `${key}=${String(value)}`);
  console[level](["[" + level + "]", msg, ...pairs].join(" "));
  if (detail.stack !== undefined) console[level](detail.stack);
}

/** The server logger: `log.error("ingest: unavailable", { route }, error)`. */
export const log = {
  debug: (msg: string, fields?: LogFields) => logLine("debug", msg, fields),
  info: (msg: string, fields?: LogFields) => logLine("info", msg, fields),
  warn: (msg: string, fields?: LogFields) => logLine("warn", msg, fields),
  error: (msg: string, fields?: LogFields, error?: unknown) =>
    logLine("error", msg, fields, error),
};
