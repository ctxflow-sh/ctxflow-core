/** A plain email: `text` is always sent, `html` is optional. */
export interface MailMessage {
  to: string;
  subject: string;
  text: string;
  html?: string;
}

type MailMode = "smtp" | "log" | "dev-log";

/** Reads the mail configuration; throws when production has neither SMTP nor the log transport. */
function resolveMode(env: NodeJS.ProcessEnv): MailMode {
  const transport = env.CTXFLOW_MAIL_TRANSPORT;
  if (transport !== undefined && transport !== "" && transport !== "log") {
    throw new Error(
      `CTXFLOW_MAIL_TRANSPORT must be "log" or unset, got "${transport}"`,
    );
  }
  if (transport === "log") return "log";
  if (env.CTXFLOW_SMTP_URL) {
    if (!env.CTXFLOW_MAIL_FROM) {
      throw new Error(
        "CTXFLOW_MAIL_FROM is required with CTXFLOW_SMTP_URL (e.g. ctxflow@example.com)",
      );
    }
    return "smtp";
  }
  if (env.NODE_ENV === "production") {
    throw new Error(
      "no mail configured: set CTXFLOW_SMTP_URL and CTXFLOW_MAIL_FROM, or CTXFLOW_MAIL_TRANSPORT=log for a local trial (links are written to the server log)",
    );
  }
  return "dev-log";
}

/** Fails fast at startup on a missing or invalid mail configuration; warns for the log transport. */
export function assertMailEnv(env: NodeJS.ProcessEnv = process.env): void {
  if (resolveMode(env) === "log") {
    console.warn(
      "[mail] WARNING: CTXFLOW_MAIL_TRANSPORT=log. Sign-in and invitation links are written to the server log; anyone with log access can sign in. Use SMTP in production.",
    );
  }
}

/** Sends one email by SMTP, or writes it to the server log when the log transport is on. */
export async function sendMail(message: MailMessage): Promise<void> {
  const env = process.env;
  const mode = resolveMode(env);
  if (mode !== "smtp") {
    console.info(
      `[mail] to ${message.to}: ${message.subject}\n${message.text}`,
    );
    return;
  }
  const { createTransport } = await import("nodemailer");
  const transport = createTransport(env.CTXFLOW_SMTP_URL);
  try {
    await transport.sendMail({ from: env.CTXFLOW_MAIL_FROM, ...message });
  } finally {
    transport.close();
  }
}
