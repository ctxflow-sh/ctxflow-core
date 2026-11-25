/** Hyperdrive binding: a connection string for the pooled path to the origin database. */
export interface HyperdriveBinding {
  connectionString: string;
}

/** `send_email` binding of Cloudflare Email Service. */
export interface SendEmailBinding {
  send(message: {
    to: string;
    from: string | { email: string; name: string };
    subject: string;
    text: string;
    html?: string;
  }): Promise<{ messageId?: string }>;
}

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === "object" && value !== null;

/** Type guard for the Hyperdrive binding. */
export function isHyperdrive(value: unknown): value is HyperdriveBinding {
  return isRecord(value) && typeof value.connectionString === "string";
}

/** Type guard for the `send_email` binding. */
export function isSendEmail(value: unknown): value is SendEmailBinding {
  return isRecord(value) && typeof value.send === "function";
}

/**
 * Reads a binding from the Worker `env` (Nitro keeps it in `globalThis.__env__`), checked by
 * `guard`. Throws when the binding is missing or has another shape.
 */
export function cloudflareBinding<T>(
  name: string,
  guard: (value: unknown) => value is T,
): T {
  const env: unknown = Reflect.get(globalThis, "__env__");
  const value = isRecord(env) ? env[name] : undefined;
  if (!guard(value)) {
    throw new Error(`Cloudflare binding ${name} is missing or invalid`);
  }
  return value;
}

/**
 * The runtime configuration variables: `process.env`, plus on Workers the string vars and
 * secrets of the Worker `env` (`globalThis.__env__`), which win. Use it instead of reading
 * `process.env` in request-time code: Workers does not always expose its vars there.
 */
export function runtimeEnv(): NodeJS.ProcessEnv {
  const env: unknown = Reflect.get(globalThis, "__env__");
  if (!isRecord(env)) return process.env;
  const strings = Object.entries(env).filter(
    (entry): entry is [string, string] => typeof entry[1] === "string",
  );
  return { ...process.env, ...Object.fromEntries(strings) };
}
