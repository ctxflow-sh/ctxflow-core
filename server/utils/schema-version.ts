import { log } from "../log";
import { latestAppliedMigration } from "./schema-version.repo";

/** Newest migration of this build (inlined by `nitro.config.ts` from the journal). */
declare const __CTXFLOW_SCHEMA_WHEN__: number;
declare const __CTXFLOW_SCHEMA_TAG__: string;

let verified: Promise<void> | undefined;

/**
 * Refuses a database whose schema is older than this build: the newest applied migration must be
 * the last one of the build. A database that is ahead (an older image started after an upgrade)
 * only logs a warning. The check runs once per process (Node) or isolate (Workers); a failure is
 * not cached, so the next call checks again.
 */
export function assertSchemaVersion(): Promise<void> {
  verified ??= verifySchemaVersion().catch((error: unknown) => {
    verified = undefined;
    throw error;
  });
  return verified;
}

async function verifySchemaVersion(): Promise<void> {
  const latest = await latestAppliedMigration();
  if (latest === null || latest < __CTXFLOW_SCHEMA_WHEN__) {
    throw new Error(
      `The database schema is older than this version of ctxflow: it needs migration ${__CTXFLOW_SCHEMA_TAG__}. ` +
        `Run the migrations as the owner role (the \`migrate\` command of the image, or \`pnpm db:migrate\`), then start the server again.`,
    );
  }
  if (latest > __CTXFLOW_SCHEMA_WHEN__) {
    log.warn(
      `The database schema is newer than this version of ctxflow (this build expects migration ${__CTXFLOW_SCHEMA_TAG__}).`,
    );
  }
}
