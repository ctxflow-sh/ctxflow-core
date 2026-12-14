import { defineNitroPlugin } from "nitropack/runtime";
import { getRequestURL } from "h3";
import { log } from "../log";
import { domainErrorOf, domainStatus } from "../orpc/infra/envelope";
import { isWorkers } from "../utils/request-scope";

/**
 * Logs what escapes every `catch` (background work, timers) as a structured error line, and
 * every unhandled or 5xx error of a request. Nitro's node preset adds its own process listeners
 * that print the error with its message in plain text; they are removed after startup and only
 * ours run.
 * An uncaught exception still ends the process with code 1, as in Node.
 */
export default defineNitroPlugin((nitroApp) => {
  nitroApp.hooks.hook("error", (error, context) => {
    const status =
      "statusCode" in error ? Number(error.statusCode) || 500 : 500;
    // A refusal of the domain (h3 wraps it as a 500) is an answer, not a bug: only its 5xx are logged.
    const domain = domainErrorOf(error);
    if (domain && domainStatus(domain) < 500) return;
    const unhandled = "unhandled" in error && error.unhandled === true;
    if (!unhandled && status < 500) return;
    const event = context.event;
    log.error(
      "request failed",
      event
        ? {
            route: getRequestURL(event).pathname,
            method: event.method,
            status,
            unhandled,
          }
        : { status, unhandled },
      error,
    );
  });
  if (import.meta.dev) return;
  // Nitro's default error handler prints `[request error] [GET] <url with query>` and the raw
  // error (SQL parameters, i.e. span payloads) through `console.error`. The error hook above
  // already logged what matters, so the print is dropped; the error response is unaffected.
  // The task runner prints a failed scheduled task the same way (with the full database
  // message); the task itself logs it as JSON, so that print is dropped too.
  const consoleError = console.error.bind(console);
  console.error = (...args: unknown[]) => {
    const first = args[0];
    if (
      typeof first === "string" &&
      (first.startsWith("[request error]") ||
        first.startsWith("Error while running scheduled task"))
    ) {
      return;
    }
    consoleError(...args);
  };
  // Workers has no process events (the runtime reports them) and no process to exit.
  if (isWorkers()) return;
  // the dev server reloads plugins: listeners would pile up
  const onRejection = (reason: unknown) => {
    log.error("unhandled rejection", {}, reason);
  };
  const onUncaught = (error: Error) => {
    log.error("uncaught exception", {}, error);
    process.exit(1);
  };
  process.on("unhandledRejection", onRejection);
  process.on("uncaughtException", onUncaught);
  // Nitro's node preset adds its listeners after the plugins have run: drop them once startup
  // is over, keeping ours.
  setImmediate(() => {
    for (const [event, ours] of [
      ["unhandledRejection", onRejection],
      ["uncaughtException", onUncaught],
    ] as const) {
      for (const listener of process.listeners(event)) {
        if (!Object.is(listener as unknown, ours))
          process.removeListener(event, listener);
      }
    }
  });
});
