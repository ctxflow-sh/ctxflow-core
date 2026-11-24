import { log } from "./log";

/**
 * Nitro error handler: logs unhandled errors and every 5xx as one structured line (route
 * without the query string, which can hold tokens; status; stack frames), then renders the
 * response with Nitro's own handler, silenced so the stack is not printed a second time.
 */
export default defineNitroErrorHandler(
  async (error, event, { defaultHandler }) => {
    const status = error.statusCode || 500;
    if (error.unhandled || error.fatal || status >= 500) {
      log.error(
        "request failed",
        {
          route: getRequestURL(event).pathname,
          method: event.method,
          status,
          unhandled: error.unhandled,
        },
        error,
      );
    }
    const res = await defaultHandler(error, event, { silent: true });
    setResponseHeaders(event, res.headers);
    setResponseStatus(event, res.status, res.statusText);
    return send(event, JSON.stringify(res.body, null, 2));
  },
);
