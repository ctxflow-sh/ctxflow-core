import { defineEventHandler, setResponseHeader } from "h3";
import { OAUTH_SCOPE_MCP } from "#shared/oauth";
import { currentOAuthIdentity, oauthEnabled } from "../../../http/oauth-token";
import { wellKnownNotFound, wellKnownPath } from "../../../http/well-known";

/**
 * Protected resource metadata (RFC 9728) of the MCP server (`/api/v1/mcp`), at
 * `/.well-known/oauth-protected-resource/api/v1/mcp` and, without a path, at the root. It names this
 * server as the authorization server, which is how an MCP client finds where to authorize after the
 * 401 of a request with no token. The REST API takes no OAuth token and has no document. 404 when
 * OAuth is off (`CTXFLOW_OAUTH=off`).
 */
export default defineEventHandler((event) => {
  const path = wellKnownPath(event);
  const { issuer, mcpResource } = currentOAuthIdentity();
  const resources = new Map([
    ["", mcpResource],
    ["api/v1/mcp", mcpResource],
  ]);
  const resource = resources.get(path);
  if (!oauthEnabled() || resource === undefined) return wellKnownNotFound();
  setResponseHeader(event, "cache-control", "public, max-age=300");
  return {
    resource,
    authorization_servers: [issuer],
    scopes_supported: [OAUTH_SCOPE_MCP],
    bearer_methods_supported: ["header"],
  };
});
