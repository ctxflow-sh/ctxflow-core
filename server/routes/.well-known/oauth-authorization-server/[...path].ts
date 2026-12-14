import { defineEventHandler, toWebRequest } from "h3";
import { oauthProviderAuthServerMetadata } from "@better-auth/oauth-provider";
import { useAuth } from "../../../http/auth";
import { oauthEnabled } from "../../../http/oauth-token";
import { wellKnownNotFound, wellKnownPath } from "../../../http/well-known";

/**
 * Authorization server metadata (RFC 8414), written by the plugin from the live configuration: the
 * endpoints, `S256`, the grants, and the registration endpoint or CIMD support only when those
 * methods are on. It is served at the root `/.well-known/oauth-authorization-server` and, as the
 * RFC asks for an issuer with a path, at `/.well-known/oauth-authorization-server/api/auth`.
 * 404 when OAuth is off (`CTXFLOW_OAUTH=off`).
 */
export default defineEventHandler(async (event) => {
  const path = wellKnownPath(event);
  if (!oauthEnabled() || (path !== "" && path !== "api/auth")) {
    return wellKnownNotFound();
  }
  return oauthProviderAuthServerMetadata(useAuth())(toWebRequest(event));
});
