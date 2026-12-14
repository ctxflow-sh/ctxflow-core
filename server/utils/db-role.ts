import { currentDbRole } from "./db-role.repo";

const ALLOW_ENV = "CTXFLOW_ALLOW_PRIVILEGED_DB_ROLE";

let verified: Promise<void> | undefined;

/**
 * Refuses a database role that skips row-level security (`SUPERUSER` or `BYPASSRLS`): with it the
 * tenant isolation does not apply. `CTXFLOW_ALLOW_PRIVILEGED_DB_ROLE=1` turns the error into a
 * warning. The check runs once per process (Node) or isolate (Workers); a failure is not cached,
 * so the next call checks again.
 */
export function assertAppDbRole(
  env: NodeJS.ProcessEnv = process.env,
): Promise<void> {
  verified ??= verifyAppDbRole(env).catch((error: unknown) => {
    verified = undefined;
    throw error;
  });
  return verified;
}

async function verifyAppDbRole(env: NodeJS.ProcessEnv): Promise<void> {
  const role = await currentDbRole();
  if (role === null || (!role.superuser && !role.bypassRls)) return;
  const message = `The database role "${role.name}" has ${
    role.superuser ? "SUPERUSER" : "BYPASSRLS"
  }, so row-level security does not apply to the app. Connect as the unprivileged ctxflow_app role.`;
  if (env[ALLOW_ENV]?.trim() === "1") {
    console.warn(`[ctxflow] WARNING: ${message} (allowed by ${ALLOW_ENV}=1)`);
    return;
  }
  throw new Error(`${message} Set ${ALLOW_ENV}=1 only to accept this risk.`);
}
