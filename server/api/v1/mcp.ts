import {
  createError,
  defineEventHandler,
  setResponseHeader,
  toWebRequest,
} from "h3";
import { contract } from "#shared/contract";
import { DomainError } from "../../errors";
import { h3ErrorOf } from "../../http/domain-to-h3";
import {
  bearerChallenge,
  MCP_PATH,
  presentedCredential,
  requireCredential,
} from "../../http/require-credential";
import { buildMcpTools, handleMcpRequest } from "../../orpc/infra/mcp";
import { router } from "../../orpc/router";

/** Build-time constant (see `replace` in `nitro.config.ts`): the version of this build. */
declare const __CTXFLOW_VERSION__: string;

const tools = buildMcpTools(contract, router);

/**
 * The MCP server (Streamable HTTP), generated from the contract; outside it, because it is not a
 * REST route. It needs `Authorization: Bearer` with a service key, a personal token or an OAuth
 * access token: MCP clients are not browsers, so a cookie session is not accepted here. The key is checked before the request
 * reaches the protocol, so a missing or bad key is a 401 and not a tool error; each tool call then
 * runs the procedure with its own `permission()` check.
 */
export default defineEventHandler(async (event) => {
  // Stateless: there is no session to stream to or to close, so only POST is served.
  if (event.method !== "POST") {
    setResponseHeader(event, "allow", "POST");
    throw createError({ statusCode: 405, statusMessage: "Method not allowed" });
  }
  const presented = presentedCredential(event);
  if (presented === undefined) {
    // No credential: the challenge names the document that tells an OAuth client where to authorize.
    setResponseHeader(
      event,
      "www-authenticate",
      bearerChallenge(MCP_PATH, false),
    );
    throw createError({ statusCode: 401, statusMessage: "Unauthorized" });
  }
  try {
    await requireCredential(event, presented);
  } catch (error) {
    if (error instanceof DomainError) throw h3ErrorOf(error);
    throw error;
  }
  return handleMcpRequest(
    tools,
    event,
    toWebRequest(event),
    __CTXFLOW_VERSION__,
  );
});
