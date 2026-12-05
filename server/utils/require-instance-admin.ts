import type { H3Event } from "h3";

/** Emails listed in `CTXFLOW_INSTANCE_ADMINS` (comma-separated), trimmed and lower-cased. Empty when unset. */
function instanceAdminEmails(): Set<string> {
  // `process.env` is populated from the Worker vars and secrets under `nodejs_compat`, as for `CTXFLOW_LICENSE_KEY`.
  const raw = process.env.CTXFLOW_INSTANCE_ADMINS ?? "";
  return new Set(
    raw
      .split(",")
      .map((entry) => entry.trim().toLowerCase())
      .filter((entry) => entry !== ""),
  );
}

/**
 * True when the user is an instance admin: a verified email that `CTXFLOW_INSTANCE_ADMINS` lists
 * (case-insensitive). Fails closed: with the variable unset or empty nobody is. Org roles never count.
 */
export function isInstanceAdmin(user: {
  email: string;
  emailVerified: boolean;
}): boolean {
  return (
    user.emailVerified && instanceAdminEmails().has(user.email.toLowerCase())
  );
}

/** Throws 401 without a session and 403 unless the user is an instance admin (see `isInstanceAdmin`). */
export async function requireInstanceAdmin(event: H3Event): Promise<void> {
  const { user } = await requireSession(event);
  if (!isInstanceAdmin(user)) {
    throw createError({ statusCode: 403, statusMessage: "Forbidden" });
  }
}
