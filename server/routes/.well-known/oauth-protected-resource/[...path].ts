import {
  createError,
  defineEventHandler,
  getRouterParam,
  setResponseHeader,
} from "h3";
import { OAUTH_SCOPE_API } from "#shared/oauth";
import { currentOAuthIdentity, oauthEnabled } from "../../../http/oauth-token";

/**
 * Protected resource metadata (RFC 9728): `/.well-known/oauth-protected-resource/<path of the
 * resource>`, one document for the MCP server (`/api/v1/mcp`) and one for the REST API (`/api/v1`).
 * Without a path it describes the MCP server. They name this server as their authorization
 * server, which is how an MCP client finds where to authorize after the 401 of a request with no
 * token. 404 when OAuth is off (`CTXFLOW_OAUTH=off`).
 */
export default defineEventHandler((event) => {
  if (event.method !== "GET" && event.method !== "HEAD") {
    setResponseHeader(event, "allow", "GET, HEAD");
    throw createError({ statusCode: 405, statusMessage: "Method Not Allowed" });
  }
  const path = (getRouterParam(event, "path") ?? "").replace(/\/+$/, "");
  const { issuer, mcpResource, apiResource } = currentOAuthIdentity();
  const resource =
    path === "" || path === "api/v1/mcp"
      ? mcpResource
      : path === "api/v1"
        ? apiResource
        : undefined;
  if (resource === undefined || !oauthEnabled()) {
    throw createError({ statusCode: 404, statusMessage: "Not Found" });
  }
  setResponseHeader(event, "cache-control", "public, max-age=300");
  return {
    resource,
    authorization_servers: [issuer],
    scopes_supported: [OAUTH_SCOPE_API],
    bearer_methods_supported: ["header"],
  };
});
