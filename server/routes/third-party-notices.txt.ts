import { createError, defineEventHandler, setResponseHeader } from "h3";
import { readFile } from "node:fs/promises";

/** Where the self-hosted image keeps the notices generated at build time (scripts/third-party-notices.ts). */
const NOTICES_FILE =
  process.env.CTXFLOW_NOTICES_FILE ?? "/licenses/THIRD_PARTY_NOTICES.txt";

/** Public third-party notices (GET and HEAD). 404 where the file does not exist (dev, Workers). */
export default defineEventHandler(async (event) => {
  if (event.method !== "GET" && event.method !== "HEAD") {
    setResponseHeader(event, "allow", "GET, HEAD");
    throw createError({ statusCode: 405, statusMessage: "Method Not Allowed" });
  }
  try {
    const text = await readFile(NOTICES_FILE, "utf8");
    setResponseHeader(event, "content-type", "text/plain; charset=utf-8");
    return text;
  } catch {
    throw createError({ statusCode: 404, statusMessage: "Not Found" });
  }
});
