import { useStorage } from "nitropack/runtime";
import {
  createError,
  defineEventHandler,
  getRequestHeader,
  setResponseHeader,
} from "h3";

/** Paths that belong to the server: their errors stay JSON or OTLP, never the app shell. */
const SERVER_PREFIX = /^\/(api|v1)(\/|$)/;

/**
 * SPA fallback: index.html for a GET/HEAD that no route or public file matched, i.e. a deep link.
 * The path may end in a dot segment (ids such as `etl.v2` are client text). The request must
 * accept HTML: a browser navigation (`text/html`), or a client with no preference (a wildcard Accept, or no
 * `Accept` header at all: curl, uptime monitors, health checks). `Accept: application/json` and the
 * like get the 404. A POST and any path under `/api` or `/v1` are a 404 too. A missing
 * `/assets/x.js` never gets here: the static layer answers it with a 404.
 */
export default defineEventHandler(async (event) => {
  const path = event.path.split("?")[0] ?? "/";
  const accept = getRequestHeader(event, "accept");
  const acceptsHtml =
    accept === undefined ||
    accept.includes("text/html") ||
    accept.includes("*/*");
  if (
    !["GET", "HEAD"].includes(event.method) ||
    !acceptsHtml ||
    SERVER_PREFIX.test(path)
  ) {
    throw createError({ statusCode: 404, statusMessage: "Not Found" });
  }
  const html = await useStorage("assets:spa").getItem<string>("index.html");
  if (html === null) {
    throw createError({ statusCode: 404, statusMessage: "Not Found" });
  }
  setResponseHeader(event, "content-type", "text/html; charset=utf-8");
  setResponseHeader(event, "cache-control", "no-cache");
  // The same URL answers 404 JSON to a client that does not accept HTML.
  setResponseHeader(event, "vary", "Accept");
  return html;
});
