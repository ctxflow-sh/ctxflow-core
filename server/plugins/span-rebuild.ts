import { defineNitroPlugin } from "nitropack/runtime";
import { logLine } from "../log";
import { assertSchemaVersion } from "../utils/schema-version";
import { isWorkers } from "../utils/request-scope";
import { upgradeMode } from "../utils/upgrade-mode";

/**
 * On Node, with `CTXFLOW_UPGRADE_MODE` `auto` or `schema-manual`, projects the chains that a new
 * version left behind in the background (`server/trace/rebuild-background.ts`). It waits for the
 * schema check of `schema-version.ts` (the same promise: a database that is behind ends the
 * process there and nothing runs here). It never delays or fails the start. Workers rebuild from
 * the deploy pipeline, never here.
 */
export default defineNitroPlugin((nitroApp) => {
  if (isWorkers()) return;
  let mode;
  try {
    mode = upgradeMode();
  } catch {
    return; // `upgrade-mode.ts` reports it and ends the process.
  }
  if (mode === "manual") return;
  const started = assertSchemaVersion()
    .then(async () => {
      const { kickRebuild } = await import("../trace/rebuild-background");
      kickRebuild();
    })
    .catch((error: unknown) => {
      // A failed schema check is reported (and ends the process) by `schema-version.ts`.
      logLine("warn", "span.rebuild_not_started", {}, error);
    });
  nitroApp.hooks.hook("close", async () => {
    await started;
    const { stopBackgroundRebuild } =
      await import("../trace/rebuild-background");
    await stopBackgroundRebuild();
  });
});
