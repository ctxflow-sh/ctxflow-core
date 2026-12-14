import { createError, defineEventHandler, readBody } from "h3";
import { z } from "zod";

/** Client documents a test registered, by `client_id` URL. */
const documents = new Map<string, unknown>();

const bodySchema = z.object({ clientId: z.url(), document: z.unknown() });

/**
 * The document registered for `input`, as the response of a fetch; undefined for a URL no test
 * registered (the real transport then runs). The CIMD plugin refuses a loopback `client_id`, so a
 * test uses a public looking host and this stands in for the network.
 */
export function testClientMetadata(
  input: RequestInfo | URL,
): Response | undefined {
  const url = input instanceof Request ? input.url : String(input);
  const document = documents.get(url);
  return document === undefined
    ? undefined
    : Response.json(document, { headers: { "cache-control": "max-age=60" } });
}

/** Test-build route `POST /api/_test/cimd-document`: registers (or replaces) the document of a `client_id` URL. */
export default defineEventHandler(async (event) => {
  const parsed = bodySchema.safeParse(await readBody(event));
  if (!parsed.success) {
    throw createError({ statusCode: 400, statusMessage: "invalid body" });
  }
  documents.set(parsed.data.clientId, parsed.data.document);
  return { ok: true };
});
