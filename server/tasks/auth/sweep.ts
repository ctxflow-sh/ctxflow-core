import { defineTask } from "nitropack/runtime";
import { log } from "../../log";
import { parseOAuthEnv } from "../../oauth/oauth.rules";
import { sweepOAuth } from "../../oauth/oauth.service";
import { isWorkers, runInScope } from "../../utils/request-scope";

/** Sweep that activity starts, at most once an hour (see `server/jobs`): deletes the expired rows the auth layer leaves behind and the idle OAuth clients. */
export default defineTask({
  meta: {
    description:
      "Delete expired verification rows, OAuth tokens and client assertions, and OAuth clients that went unused",
  },
  async run() {
    try {
      const { clientIdleDays } = parseOAuthEnv(process.env);
      // Own DB client on Workers (a task run has no request scope of its own on Workers).
      return { result: await runInScope(() => sweepOAuth(clientIdleDays)) };
    } catch (error) {
      log.error("auth.sweep_failed", {}, error);
      // See `text:sweep`: on Workers a rethrow would print the database message.
      if (isWorkers()) {
        return {
          result: {
            verifications: 0,
            refreshTokens: 0,
            accessTokens: 0,
            assertions: 0,
            clients: 0,
            failed: 1,
          },
        };
      }
      throw error;
    }
  },
});
