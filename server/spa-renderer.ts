/** Paths that belong to the server: their errors stay JSON or OTLP, never the app shell. */
const SERVER_PREFIX = /^\/(api|v1)(\/|$)/;

/**
 * SPA fallback: index.html for a GET/HEAD navigation (the browser asks for `text/html`) that no
 * route or public file matched, i.e. a deep link. The path may end in a dot segment (ids such as
 * `etl.v2` are client text). Anything else is a 404: a POST, a fetch or script request (a stale
 * `/assets/x.js` never receives HTML) and any path under `/api` or `/v1`.
 */
export default defineEventHandler(async (event) => {
  const path = event.path.split("?")[0] ?? "/";
  const isNavigation =
    ["GET", "HEAD"].includes(event.method) &&
    (getRequestHeader(event, "accept") ?? "").includes("text/html");
  if (!isNavigation || SERVER_PREFIX.test(path)) {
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
