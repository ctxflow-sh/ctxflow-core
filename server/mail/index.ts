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

type MailMode = "smtp" | "cloudflare" | "log" | "dev-log";

/** Reads the mail configuration; throws when production has neither SMTP nor the log transport. */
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
    if (!env.CTXFLOW_MAIL_FROM) {
      throw new Error(
        "CTXFLOW_MAIL_FROM is required with CTXFLOW_MAIL_TRANSPORT=cloudflare (an address of the verified sender domain)",
      );
    }
    return "cloudflare";
  }
  if (env.CTXFLOW_SMTP_URL) {
    if (!env.CTXFLOW_MAIL_FROM) {
      throw new Error(
        "CTXFLOW_MAIL_FROM is required with CTXFLOW_SMTP_URL (e.g. ctxflow@example.com)",
      );
    }
    if (!/^smtps?:\/\//.test(env.CTXFLOW_SMTP_URL)) {
      throw new Error("CTXFLOW_SMTP_URL must start with smtps:// or smtp://");
    }
    assertSafeSmtpUrl(env);
    return "smtp";
  }
  if (import.meta.dev) return "dev-log";
  throw new Error(
    "no mail configured: set CTXFLOW_SMTP_URL and CTXFLOW_MAIL_FROM, CTXFLOW_MAIL_TRANSPORT=cloudflare (Workers) or CTXFLOW_MAIL_TRANSPORT=log for a local trial (links are written to the server log)",
  );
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

/** Fails fast at startup on a missing or invalid mail configuration; warns for the log transport. */
export function assertMailEnv(env: NodeJS.ProcessEnv = process.env): void {
  const mode = resolveMode(env);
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

/** `Name <addr>` (as written for SMTP) becomes the binding's address object; a bare address stays. */
function parseAddress(value: string): string | { email: string; name: string } {
  const open = value.lastIndexOf("<");
  const close = value.lastIndexOf(">");
  if (open < 1 || close !== value.length - 1) return value.trim();
  return {
    name: value.slice(0, open).trim(),
    email: value.slice(open + 1, close).trim(),
  };
}

/** Sends one email by Cloudflare Email Service (`send_email` binding, Workers only). */
async function sendByCloudflare(
  message: MailMessage,
  from: string,
): Promise<void> {
  if (!isWorkers()) {
    throw new Error("CTXFLOW_MAIL_TRANSPORT=cloudflare only works on Workers");
  }
  await cloudflareBinding(EMAIL_BINDING, isSendEmail).send({
    from: parseAddress(from),
    ...message,
  });
}

/**
 * Sends one email by SMTP or Cloudflare Email Service, or writes it to the server log when the
 * log transport is on. Only the log transport ever writes the message (and its link) to the log.
 */
export async function sendMail(message: MailMessage): Promise<void> {
  const env = process.env;
  const mode = resolveMode(env);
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
