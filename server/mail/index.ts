import nodemailer from "nodemailer";
import type SMTPTransport from "nodemailer/lib/smtp-transport";
import { log } from "../log";
import { cloudflareBinding, isSendEmail } from "../utils/cloudflare-env";
import { isWorkers } from "../utils/request-scope";

/** `send_email` binding name (see `wrangler.jsonc`). */
const EMAIL_BINDING = "EMAIL";

/** A plain email: `text` is always sent, `html` is optional. */
export interface MailMessage {
  to: string;
  subject: string;
  text: string;
  html?: string;
}

type MailMode = "smtp" | "cloudflare" | "log" | "dev-log" | "none";

/** Reads the mail configuration; `none` when no transport is configured (outside dev). Throws on an invalid one. */
function resolveMode(env: NodeJS.ProcessEnv): MailMode {
  const transport = env.CTXFLOW_MAIL_TRANSPORT;
  if (
    transport !== undefined &&
    transport !== "" &&
    transport !== "log" &&
    transport !== "cloudflare"
  ) {
    throw new Error(
      `CTXFLOW_MAIL_TRANSPORT must be "log", "cloudflare" or unset, got "${transport}"`,
    );
  }
  if (transport === "log") return "log";
  if (transport === "cloudflare") {
    if (!isWorkers()) {
      throw new Error(
        "CTXFLOW_MAIL_TRANSPORT=cloudflare only works on Workers",
      );
    }
    assertMailFrom(
      env,
      "CTXFLOW_MAIL_TRANSPORT=cloudflare (an address of the verified sender domain)",
    );
    return "cloudflare";
  }
  if (env.CTXFLOW_SMTP_URL) {
    if (isWorkers()) {
      throw new Error(
        "CTXFLOW_SMTP_URL does not work on Workers (no SMTP sockets); use CTXFLOW_MAIL_TRANSPORT=cloudflare",
      );
    }
    assertMailFrom(env, "CTXFLOW_SMTP_URL (e.g. ctxflow@example.com)");
    if (!/^smtps?:\/\//.test(env.CTXFLOW_SMTP_URL)) {
      throw new Error("CTXFLOW_SMTP_URL must start with smtps:// or smtp://");
    }
    assertSafeSmtpUrl(env);
    return "smtp";
  }
  if (import.meta.dev) return "dev-log";
  return "none";
}

/** Whether a mail transport is configured: false means `sendMail` cannot send. */
export function mailConfigured(env: NodeJS.ProcessEnv = process.env): boolean {
  return resolveMode(env) !== "none";
}

/** Query parameters of the SMTP URL that switch TLS off, unless plaintext is explicitly allowed. */
function assertSafeSmtpUrl(env: NodeJS.ProcessEnv): void {
  if (allowPlaintext(env)) return;
  const params = new URL(env.CTXFLOW_SMTP_URL ?? "").searchParams;
  const off = (name: string): boolean =>
    ["0", "false"].includes(params.get(name)?.toLowerCase() ?? "");
  const on = (name: string): boolean =>
    ["1", "true"].includes(params.get(name)?.toLowerCase() ?? "");
  const weak =
    on("ignoreTLS") ||
    off("requireTLS") ||
    off("secure") ||
    [...params.keys()].some((k) => /reject/i.test(k) && off(k));
  if (weak) {
    throw new Error(
      "CTXFLOW_SMTP_URL turns TLS off (ignoreTLS, requireTLS=false, secure=false or rejectUnauthorized=false); set CTXFLOW_SMTP_ALLOW_PLAINTEXT=1 to allow it",
    );
  }
}

/** True when plain (unencrypted) SMTP is explicitly allowed, for local relays such as Mailpit. */
function allowPlaintext(env: NodeJS.ProcessEnv): boolean {
  return env.CTXFLOW_SMTP_ALLOW_PLAINTEXT === "1";
}

/** Transport options: `smtps://` is TLS from the start; `smtp://` must upgrade with STARTTLS unless plaintext is allowed. */
function smtpOptions(env: NodeJS.ProcessEnv): SMTPTransport.Options {
  return env.CTXFLOW_SMTP_URL?.startsWith("smtp://") && !allowPlaintext(env)
    ? { requireTLS: true }
    : {};
}

/**
 * Fails fast at startup on an invalid mail configuration, and on a missing one when `required`
 * (the sign-in links go by email); warns for the log transport.
 */
export function assertMailEnv(
  required: boolean,
  env: NodeJS.ProcessEnv = process.env,
): void {
  const mode = resolveMode(env);
  if (mode === "none" && required) {
    throw new Error(
      "no mail configured, and sign-in by email link (CTXFLOW_AUTH_METHODS=magic-link) needs it to send the links: set CTXFLOW_SMTP_URL and CTXFLOW_MAIL_FROM, CTXFLOW_MAIL_TRANSPORT=cloudflare (Workers) or CTXFLOW_MAIL_TRANSPORT=log for a local trial (links are written to the server log)",
    );
  }
  if (mode === "smtp" && allowPlaintext(env)) {
    log.warn(
      "mail: CTXFLOW_SMTP_ALLOW_PLAINTEXT=1. SMTP may run without TLS; use it only for a local relay.",
    );
  }
  if (mode === "log") {
    log.warn(
      "mail: CTXFLOW_MAIL_TRANSPORT=log. Sign-in and invitation links are written to the server log; anyone with log access can sign in. Use SMTP in production.",
    );
  }
}

const BARE_ADDRESS = /^[^\s@<>",]+@[^\s@<>",]+$/;

/**
 * Parses a sender as written for SMTP: `addr@host`, `<addr@host>` or `Name <addr@host>` (the
 * name may be quoted). Returns a bare address string, or an address object when there is a
 * name; null when it is not a single valid address.
 */
function parseAddress(
  value: string,
): string | { email: string; name: string } | null {
  const text = value.trim();
  if (BARE_ADDRESS.test(text)) return text;
  if (!text.endsWith(">")) return null;
  const open = text.lastIndexOf("<");
  if (open < 0) return null;
  const email = text.slice(open + 1, -1).trim();
  if (!BARE_ADDRESS.test(email)) return null;
  let name = text.slice(0, open).trim();
  if (name.length >= 2 && name.startsWith('"') && name.endsWith('"')) {
    name = name.slice(1, -1).replace(/\\(.)/g, "$1");
  }
  return name === "" ? email : { email, name };
}

/** Throws unless `CTXFLOW_MAIL_FROM` is set and is a single valid address. */
function assertMailFrom(env: NodeJS.ProcessEnv, why: string): void {
  if (!env.CTXFLOW_MAIL_FROM) {
    throw new Error(`CTXFLOW_MAIL_FROM is required with ${why}`);
  }
  if (parseAddress(env.CTXFLOW_MAIL_FROM) === null) {
    throw new Error(
      'CTXFLOW_MAIL_FROM must be one address: "addr@host" or "Name <addr@host>"',
    );
  }
}

/** Sends one email by Cloudflare Email Service (`send_email` binding, Workers only). */
async function sendByCloudflare(
  message: MailMessage,
  from: string,
): Promise<void> {
  const address = parseAddress(from);
  if (address === null) throw new Error("CTXFLOW_MAIL_FROM is not valid");
  await cloudflareBinding(EMAIL_BINDING, isSendEmail).send({
    from: address,
    ...message,
  });
}

/**
 * Sends one email by SMTP or Cloudflare Email Service, or writes it to the server log when the
 * log transport is on. Only the log transport ever writes the message (and its link) to the log.
 * Throws when no transport is configured: callers that can go on without mail check `mailConfigured`.
 */
export async function sendMail(message: MailMessage): Promise<void> {
  const env = process.env;
  const mode = resolveMode(env);
  if (mode === "none") throw new Error("no mail transport is configured");
  if (mode === "cloudflare") {
    await sendByCloudflare(message, env.CTXFLOW_MAIL_FROM ?? "");
    return;
  }
  if (mode !== "smtp") {
    log.info(`mail: to ${message.to}: ${message.subject}\n${message.text}`);
    return;
  }
  // eslint-disable-next-line sonarjs/no-clear-text-protocols -- smtps:// or STARTTLS (requireTLS) by default; plain SMTP only with CTXFLOW_SMTP_ALLOW_PLAINTEXT=1
  const transport = nodemailer.createTransport({
    url: env.CTXFLOW_SMTP_URL,
    ...smtpOptions(env),
  });
  try {
    await transport.sendMail({ from: env.CTXFLOW_MAIL_FROM, ...message });
  } finally {
    transport.close();
  }
}
