import { stripTrailingSlashes, type OAuthClientOrigin } from "#shared/oauth";

/** Public hosts that may receive the redirect of a dynamically registered client, unless the operator sets the list. */
const DEFAULT_DCR_REDIRECT_HOSTS = [
  "claude.ai",
  "chatgpt.com",
  "www.cursor.com",
] as const;

/** Most redirect URIs, and longest client name, that a dynamic registration may carry. */
const MAX_REDIRECT_URIS = 5;
const MAX_TEXT_LENGTH = 200;

/** Dynamic registrations accepted in one hour, and live dynamic clients, before the endpoint answers 429. */
export const DCR_MAX_PER_HOUR = 100;
export const DCR_MAX_CLIENTS = 5_000;

/** Days a client that registered itself (CIMD or DCR) may go without a consent or a token before the sweep deletes it. */
const DEFAULT_CLIENT_IDLE_DAYS = 30;

/** What the operator switched on, from the environment. */
export interface OAuthConfig {
  /** Master switch: off = no OAuth plugin, no metadata, no `resource_metadata`. */
  enabled: boolean;
  cimd: { enabled: boolean; hosts: readonly string[] };
  dcr: { enabled: boolean; redirectHosts: readonly string[] };
  /** Days of inactivity after which a CIMD or DCR client is deleted. */
  clientIdleDays: number;
}

function parseSwitch(name: string, raw: string | undefined): boolean {
  const text = raw?.trim().toLowerCase() ?? "";
  if (text === "") return true;
  if (text === "on") return true;
  if (text === "off") return false;
  throw new Error(`${name} must be "on" or "off" (got "${raw ?? ""}")`);
}

/** A comma separated list of bare host names, lowercase; throws on an item that is not a host (no scheme, port or path). */
function parseHosts(name: string, raw: string | undefined): string[] {
  const text = raw?.trim() ?? "";
  if (text === "") return [];
  return text.split(",").map((item) => {
    const host = item.trim().toLowerCase();
    let parsed: URL | undefined;
    try {
      parsed = new URL(`https://${host}`);
    } catch {
      parsed = undefined;
    }
    if (host === "" || parsed === undefined || parsed.host !== host) {
      throw new Error(
        `${name} must be a comma separated list of host names, without scheme, port or path (got "${item.trim()}")`,
      );
    }
    return host;
  });
}

/**
 * The OAuth switches of the environment, validated: `CTXFLOW_OAUTH`, `CTXFLOW_OAUTH_CIMD`,
 * `CTXFLOW_OAUTH_DCR` (`on`/`off`, default on), `CTXFLOW_OAUTH_CIMD_HOSTS` (hosts that may publish a
 * client document; empty = any public host), `CTXFLOW_OAUTH_REDIRECT_HOSTS` (hosts of the https redirect of a
 * dynamic client; unset = `DEFAULT_DCR_REDIRECT_HOSTS`, empty = loopback only) and
 * `CTXFLOW_OAUTH_CLIENT_IDLE_DAYS`. Throws on a value that would silently change the policy.
 */
export function parseOAuthEnv(
  env: Record<string, string | undefined>,
): OAuthConfig {
  const idle = env.CTXFLOW_OAUTH_CLIENT_IDLE_DAYS?.trim() ?? "";
  const idleDays = idle === "" ? DEFAULT_CLIENT_IDLE_DAYS : Number(idle);
  if (!Number.isInteger(idleDays) || idleDays < 1 || idleDays > 3650) {
    throw new Error(
      `CTXFLOW_OAUTH_CLIENT_IDLE_DAYS must be a whole number of days from 1 to 3650 (got "${idle}")`,
    );
  }
  const redirectRaw = env.CTXFLOW_OAUTH_REDIRECT_HOSTS;
  return {
    enabled: parseSwitch("CTXFLOW_OAUTH", env.CTXFLOW_OAUTH),
    cimd: {
      enabled: parseSwitch("CTXFLOW_OAUTH_CIMD", env.CTXFLOW_OAUTH_CIMD),
      hosts: parseHosts(
        "CTXFLOW_OAUTH_CIMD_HOSTS",
        env.CTXFLOW_OAUTH_CIMD_HOSTS,
      ),
    },
    dcr: {
      enabled: parseSwitch("CTXFLOW_OAUTH_DCR", env.CTXFLOW_OAUTH_DCR),
      redirectHosts:
        redirectRaw === undefined
          ? DEFAULT_DCR_REDIRECT_HOSTS
          : parseHosts("CTXFLOW_OAUTH_REDIRECT_HOSTS", redirectRaw),
    },
    clientIdleDays: idleDays,
  };
}

/** The identifiers of the server: the issuer (the Better Auth base URL) and the two protected resources. */
export interface OAuthIdentity {
  issuer: string;
  /** The MCP server. */
  mcpResource: string;
  /** The REST API. */
  apiResource: string;
}

/** The issuer and the resources of an instance, from its public URL (`BETTER_AUTH_URL`). */
export function oauthIdentity(baseUrl: string): OAuthIdentity {
  const base = stripTrailingSlashes(baseUrl);
  return {
    issuer: `${base}/api/auth`,
    mcpResource: `${base}/api/v1/mcp`,
    apiResource: `${base}/api/v1`,
  };
}

const LOOPBACK_HOSTS = new Set(["localhost", "127.0.0.1", "[::1]"]);

/**
 * Whether a dynamic client may register `uri` as a redirect: `http` to the loopback of the user's
 * own machine on any port (RFC 8252 section 7.3), or `https` to a host of the allowlist on the
 * default port. No credentials, no fragment, nothing else (a custom scheme is not accepted).
 */
function isAllowedDcrRedirect(
  uri: string,
  httpsHosts: readonly string[],
): boolean {
  let url: URL;
  try {
    url = new URL(uri);
  } catch {
    return false;
  }
  if (url.username !== "" || url.password !== "" || uri.includes("#")) {
    return false;
  }
  if (url.protocol === "http:") return LOOPBACK_HOSTS.has(url.hostname);
  return (
    url.protocol === "https:" &&
    url.port === "" &&
    httpsHosts.includes(url.hostname)
  );
}

/** A refusal of a registration, in the words of RFC 7591. */
export interface RegistrationRefusal {
  error: "invalid_client_metadata" | "invalid_redirect_uri";
  description: string;
}

const DCR_GRANTS = ["authorization_code", "refresh_token"];

/** Fields of the registration request that only a client with a secret or a key needs: a dynamic client may not set them. */
const DCR_FORBIDDEN_FIELDS = [
  "jwks",
  "jwks_uri",
  "software_statement",
  "backchannel_logout_uri",
  "backchannel_logout_session_required",
  "post_logout_redirect_uris",
  "subject_type",
  "dpop_bound_access_tokens",
];

/** Display fields cut to `MAX_TEXT_LENGTH`. */
const DCR_TEXT_FIELDS = [
  "client_name",
  "client_uri",
  "logo_uri",
  "tos_uri",
  "policy_uri",
];

function strings(value: unknown): string[] | undefined {
  return Array.isArray(value) && value.every((v) => typeof v === "string")
    ? value
    : undefined;
}

/**
 * Checks the request of a dynamic registration (RFC 7591) and returns the fields to force on it,
 * or the refusal. Only public clients (`token_endpoint_auth_method` none, which is also the value
 * set when the request omits it: the default of RFC 7591 would hand out a secret), only the
 * authorization code and refresh grants, a redirect that `isAllowedDcrRedirect` accepts, no key
 * material, and display texts of bounded length. PKCE is required for a public client by the
 * plugin. The plugin's own schema drops `metadata`, so a client cannot claim to be one of the CLI.
 */
export function limitDynamicRegistration(
  body: unknown,
  httpsHosts: readonly string[],
):
  | { ok: true; overrides: Record<string, unknown> }
  | { ok: false; refusal: RegistrationRefusal } {
  const refuse = (
    error: RegistrationRefusal["error"],
    description: string,
  ): { ok: false; refusal: RegistrationRefusal } => ({
    ok: false,
    refusal: { error, description },
  });
  const input: Record<string, unknown> =
    typeof body === "object" && body !== null ? { ...body } : {};
  if ((input.token_endpoint_auth_method ?? "none") !== "none") {
    return refuse(
      "invalid_client_metadata",
      'only public clients register themselves: token_endpoint_auth_method must be "none"',
    );
  }
  const forbidden = DCR_FORBIDDEN_FIELDS.find(
    (key) => input[key] !== undefined,
  );
  if (forbidden !== undefined) {
    return refuse(
      "invalid_client_metadata",
      `${forbidden} is not accepted in a dynamic registration`,
    );
  }
  const grants = strings(input.grant_types) ?? ["authorization_code"];
  if (grants.length === 0 || grants.some((g) => !DCR_GRANTS.includes(g))) {
    return refuse(
      "invalid_client_metadata",
      "grant_types may only be authorization_code and refresh_token",
    );
  }
  const redirects = strings(input.redirect_uris);
  if (
    redirects === undefined ||
    redirects.length === 0 ||
    redirects.length > MAX_REDIRECT_URIS
  ) {
    return refuse(
      "invalid_redirect_uri",
      `redirect_uris must list from 1 to ${MAX_REDIRECT_URIS} URIs`,
    );
  }
  if (redirects.some((uri) => !isAllowedDcrRedirect(uri, httpsHosts))) {
    return refuse(
      "invalid_redirect_uri",
      "a redirect URI must be http on localhost, 127.0.0.1 or [::1] (any port), or https on a host this server allows",
    );
  }
  const overrides: Record<string, unknown> = {
    token_endpoint_auth_method: "none",
    grant_types: grants,
    response_types: ["code"],
  };
  for (const key of DCR_TEXT_FIELDS) {
    const value = input[key];
    if (typeof value === "string")
      overrides[key] = value.slice(0, MAX_TEXT_LENGTH);
  }
  return { ok: true, overrides };
}

/**
 * How a stored client got registered: CIMD by its discovery id, the CLI by its mark in
 * `metadata.registration`, else it registered itself. Only the CLI writes `metadata`: the
 * registration endpoint drops it from the request, so the mark cannot be forged.
 */
export function clientOrigin(client: {
  clientDiscoveryId: string | null;
  metadata: unknown;
}): OAuthClientOrigin {
  if (client.clientDiscoveryId !== null) return "cimd";
  const registration =
    typeof client.metadata === "object" &&
    client.metadata !== null &&
    "registration" in client.metadata
      ? client.metadata.registration
      : undefined;
  return registration === "cli" ? "cli" : "dcr";
}

/** The claims of a verified access token that the server reads. */
export interface AccessTokenClaims {
  userId: string;
  clientId: string;
  organizationId: string;
  scopes: readonly string[];
}

/** Reads the claims we need from a verified JWT payload; undefined when one is missing (a token that was not issued by us for an organization). */
export function readAccessTokenClaims(payload: {
  sub?: unknown;
  azp?: unknown;
  org?: unknown;
  scope?: unknown;
}): AccessTokenClaims | undefined {
  const { sub, azp, org, scope } = payload;
  if (typeof sub !== "string" || typeof azp !== "string") return undefined;
  if (typeof org !== "string" || typeof scope !== "string") return undefined;
  return {
    userId: sub,
    clientId: azp,
    organizationId: org,
    scopes: scope.split(" ").filter((s) => s !== ""),
  };
}
