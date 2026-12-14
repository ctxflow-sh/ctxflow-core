import { defineEventHandler, setResponseHeader } from "h3";
import { OAUTH_SCOPE_API } from "#shared/oauth";
import { currentOAuthIdentity, oauthEnabled } from "../../../http/oauth-token";
import { wellKnownNotFound, wellKnownPath } from "../../../http/well-known";

/**
 * Protected resource metadata (RFC 9728): `/.well-known/oauth-protected-resource/<path of the
 * resource>`, one document for the MCP server (`/api/v1/mcp`) and one for the REST API (`/api/v1`).
 * Without a path it describes the MCP server. They name this server as their authorization
 * server, which is how an MCP client finds where to authorize after the 401 of a request with no
 * token. 404 when OAuth is off (`CTXFLOW_OAUTH=off`).
 */
export default defineEventHandler((event) => {
  const path = wellKnownPath(event);
  const { issuer, mcpResource, apiResource } = currentOAuthIdentity();
  const resources = new Map([
    ["", mcpResource],
    ["api/v1/mcp", mcpResource],
    ["api/v1", apiResource],
  ]);
  const resource = resources.get(path);
  if (!oauthEnabled() || resource === undefined) return wellKnownNotFound();
  setResponseHeader(event, "cache-control", "public, max-age=300");
  return {
    resource,
    authorization_servers: [issuer],
    scopes_supported: [OAUTH_SCOPE_API],
    bearer_methods_supported: ["header"],
  };
});
