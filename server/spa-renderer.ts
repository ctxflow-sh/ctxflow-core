/** Paths that belong to the server: their errors stay JSON or OTLP, never the app shell. */
const SERVER_PREFIX = /^\/(api|v1)(\/|$)/;

/**
 * SPA fallback: index.html for a GET/HEAD of an extensionless path that no route or public file
 * matched (a deep link). Anything else is a 404: a POST, a missing `/assets/x.js` (a stale asset
 * URL never receives HTML), and any path under `/api` or `/v1`.
 */
export default defineEventHandler(async (event) => {
  const path = event.path.split("?")[0] ?? "/";
  const isPage = !/\.[a-z0-9]+$/i.test(path) && !SERVER_PREFIX.test(path);
  if (!["GET", "HEAD"].includes(event.method) || !isPage) {
    throw createError({ statusCode: 404, statusMessage: "Not Found" });
  }
  const html = await useStorage("assets:spa").getItem<string>("index.html");
  if (html === null) {
    throw createError({ statusCode: 404, statusMessage: "Not Found" });
  }
  setResponseHeader(event, "content-type", "text/html; charset=utf-8");
  setResponseHeader(event, "cache-control", "no-cache");
  return html;
});
