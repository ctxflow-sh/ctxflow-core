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

/** True when `CTXFLOW_INSTANCE_ADMINS` lists at least one email (the setup page needs someone who may complete it). */
export function hasInstanceAdmins(): boolean {
  return instanceAdminEmails().size > 0;
}
