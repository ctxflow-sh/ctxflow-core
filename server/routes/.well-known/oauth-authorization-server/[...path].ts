import {
  createError,
  defineEventHandler,
  getRouterParam,
  setResponseHeader,
  toWebRequest,
} from "h3";
import { oauthProviderAuthServerMetadata } from "@better-auth/oauth-provider";
import { useAuth } from "../../../http/auth";
import { oauthEnabled } from "../../../http/oauth-token";

/**
 * Authorization server metadata (RFC 8414), written by the plugin from the live configuration: the
 * endpoints, `S256`, the grants, and the registration endpoint or CIMD support only when those
 * methods are on. It is served at the root `/.well-known/oauth-authorization-server` and, as the
 * RFC asks for an issuer with a path, at `/.well-known/oauth-authorization-server/api/auth`.
 * 404 when OAuth is off (`CTXFLOW_OAUTH=off`).
 */
export default defineEventHandler(async (event) => {
  if (event.method !== "GET" && event.method !== "HEAD") {
    setResponseHeader(event, "allow", "GET, HEAD");
    throw createError({ statusCode: 405, statusMessage: "Method Not Allowed" });
  }
  const path = (getRouterParam(event, "path") ?? "").replace(/\/+$/, "");
  if ((path !== "" && path !== "api/auth") || !oauthEnabled()) {
    throw createError({ statusCode: 404, statusMessage: "Not Found" });
  }
  return oauthProviderAuthServerMetadata(useAuth())(toWebRequest(event));
});
