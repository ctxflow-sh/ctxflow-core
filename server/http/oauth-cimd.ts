import type { ClientMetadataResourceFetch } from "@better-auth/oauth-provider";
import { isWorkers } from "../utils/request-scope";

/** Build-time switch (see `replace` in `nitro.config.ts`): `true` only in the test build. */
declare const __CTXFLOW_TEST_BUILD__: boolean;

/**
 * The transport that reads a Client ID Metadata Document (the client's own `client_id` URL). The
 * plugin keeps the limits that do not depend on the transport: https only, a public host in the
 * URL, no redirect followed, 5 KB, a timeout. What a transport must add is the resolution of the
 * host name:
 * - Node (self-hosted): `@better-auth/cimd/node` resolves the name once, refuses a private
 *   address and pins the connection to the address it checked.
 * - Workers: the `fetch` of Workers leaves from the Cloudflare edge and cannot reach the
 *   operator's private network, so it needs no pinning; this one only enforces https and a read
 *   method and never follows a redirect (the 3xx response goes back to the plugin, which refuses it).
 * The test build answers a document that a test registered (`server/test-build/cimd-documents.ts`).
 */
export const fetchClientMetadataResource: ClientMetadataResourceFetch = async (
  input,
  init,
) => {
  if (__CTXFLOW_TEST_BUILD__) {
    const { testClientMetadata } = await import("../test-build/cimd-documents");
    const document = testClientMetadata(input);
    if (document !== undefined) return document;
  }
  if (!isWorkers()) {
    const node = await import("@better-auth/cimd/node");
    return node.fetchClientMetadataResource(input, init);
  }
  const request = new Request(input, { ...init, redirect: "manual" });
  if (new URL(request.url).protocol !== "https:") {
    throw new TypeError("metadata documents are read over https only");
  }
  if (request.method !== "GET" && request.method !== "HEAD") {
    throw new TypeError("metadata documents are read with GET or HEAD only");
  }
  return fetch(request);
};
