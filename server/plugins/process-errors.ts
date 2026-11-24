import { log } from "../log";

/** Logs what escapes every `catch` (background work, timers) as a structured error line. */
export default defineNitroPlugin(() => {
  if (import.meta.dev) return; // the dev server reloads plugins: listeners would pile up
  process.on("unhandledRejection", (reason) => {
    log.error("unhandled rejection", {}, reason);
  });
  process.on("uncaughtException", (error) => {
    log.error("uncaught exception", {}, error);
    process.exit(1);
  });
});
