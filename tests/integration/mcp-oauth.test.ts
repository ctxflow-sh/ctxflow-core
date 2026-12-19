import { execFile } from "node:child_process";
import { createHash, randomBytes, randomUUID } from "node:crypto";
import { promisify } from "node:util";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { z } from "zod";
import { ORG_ROLES, type OrgRole } from "../../shared/access";
import {
  runTaskUntil,
  sendJson,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { goBinaryPath } from "../support/server.ts";
import { AUTH_SECRET, seedSession, seedTenant } from "./seed.ts";
import {
  api,
  apiCredentials,
  seedWorld,
  snapshotTenant,
  type World,
  type WorldOrg,
} from "./world.ts";

/**
 * OAuth for MCP: metadata
 * documents, client registration, authorize, consent (with the organization choice), token, refresh
 * and its reuse, revoke, the consent screens (`oauth.consentClient`, `oauth.consents.*`), grant
 * wipes, the sweep, and the use of the access token on the MCP endpoint.
 */

const run = promisify(execFile);

let admin: postgres.Sql;
let server: RunningServer;
let offServer: RunningServer;
let noDcrServer: RunningServer;
let world: World;
/** The user with two organizations. */
let twoOrgUserId = "";
/** Sessions of that user, with org A and with org B active; the user is a member of both. */
let twoOrgCookieA = "";
let twoOrgCookieB = "";
const servers: RunningServer[] = [];

const REDIRECT = "http://127.0.0.1:8123/callback";
const mcpResource = (): string => `${server.baseUrl}/api/v1/mcp`;

async function start(env: Record<string, string> = {}): Promise<RunningServer> {
  const s = await startServer(env);
  servers.push(s);
  return s;
}

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await start({ CTXFLOW_TRUSTED_IP_HEADER: "x-forwarded-for" });
  offServer = await start({ CTXFLOW_OAUTH: "off" });
  noDcrServer = await start({ CTXFLOW_OAUTH_DCR: "off" });
  world = await seedWorld(admin, server);
  const email = `two-org-${randomUUID()}@example.test`;
  twoOrgCookieA = await seedSession(
    admin,
    world.A.tenant,
    undefined,
    "member",
    email,
  );
  twoOrgCookieB = await seedSession(
    admin,
    world.B.tenant,
    undefined,
    "member",
    email,
  );
  const [user] = await admin<
    { id: string }[]
  >`select id from "user" where email = ${email}`;
  twoOrgUserId = user?.id ?? "";
});

afterAll(async () => {
  for (const s of servers) s.process.kill("SIGTERM");
  await admin?.end();
});

// ---- helpers ----------------------------------------------------------------------------------

const errorSchema = z.object({ code: z.string(), message: z.string() });
const registrationSchema = z.object({
  client_id: z.string(),
  token_endpoint_auth_method: z.string(),
  scope: z.string().optional(),
  client_secret: z.string().optional(),
});
const tokensSchema = z.object({
  access_token: z.string(),
  refresh_token: z.string().optional(),
  expires_in: z.number(),
  token_type: z.string(),
  scope: z.string().optional(),
});
type Tokens = z.infer<typeof tokensSchema>;
const oauthErrorSchema = z.object({ error: z.string() });
const connectedAppsSchema = z.array(
  z.object({
    id: z.string(),
    clientName: z.string(),
    origin: z.enum(["cimd", "cli", "dcr"]),
    host: z.string().nullable(),
    redirectsBound: z.boolean(),
    organizationId: z.string().nullable(),
    organizationName: z.string().nullable(),
    approvedAt: z.iso.datetime(),
    lastUsedAt: z.iso.datetime().nullable(),
  }),
);
const consentClientSchema = z.object({
  clientId: z.string(),
  name: z.string(),
  origin: z.enum(["cimd", "cli", "dcr"]),
  host: z.string().nullable(),
  redirectsBound: z.boolean(),
  redirectUriRegistered: z.boolean(),
  organizations: z.array(
    z.object({ id: z.string(), name: z.string(), role: z.string() }),
  ),
});

/**
 * Headers of a call to `/api/auth/oauth2/*`: a fresh client address per call, so the per-address
 * rate limit of the auth routes (429) never decides a test. The server trusts `x-forwarded-for`.
 */
function fresh(extra: Record<string, string> = {}): Record<string, string> {
  const n = randomBytes(3);
  return {
    "x-forwarded-for": `10.${n[0]}.${n[1]}.${n[2]}`,
    ...extra,
  };
}

function register(
  body: Record<string, unknown>,
  target: RunningServer = server,
): Promise<Response> {
  return fetch(`${target.baseUrl}/api/auth/oauth2/register`, {
    method: "POST",
    headers: fresh({ "content-type": "application/json" }),
    body: JSON.stringify(body),
  });
}

/** Registers a public client through the registration endpoint (RFC 7591) and returns its id. */
async function registerClient(
  name: string,
  redirectUris: string[] = [REDIRECT],
): Promise<string> {
  const res = await register({
    client_name: name,
    redirect_uris: redirectUris,
    token_endpoint_auth_method: "none",
    grant_types: ["authorization_code", "refresh_token"],
    response_types: ["code"],
    scope: "mcp offline_access",
  });
  expect(res.status, await res.clone().text()).toBe(201);
  return registrationSchema.parse(await res.json()).client_id;
}

interface Pkce {
  verifier: string;
  challenge: string;
}
function pkce(): Pkce {
  const verifier = randomBytes(32).toString("base64url");
  return {
    verifier,
    challenge: createHash("sha256").update(verifier).digest("base64url"),
  };
}

interface AuthorizeParams {
  clientId: string;
  redirectUri?: string;
  scope?: string;
  resource?: string | null;
  challenge?: string | null;
  state?: string;
}

/** The address `GET /oauth2/authorize` sends the browser to (a 302, or the same address as JSON). */
async function authorizeLocation(
  params: AuthorizeParams,
  cookie: string | undefined,
): Promise<URL> {
  const query = new URLSearchParams({
    response_type: "code",
    client_id: params.clientId,
    redirect_uri: params.redirectUri ?? REDIRECT,
    scope: params.scope ?? "mcp offline_access",
    state: params.state ?? "s-1",
  });
  if (params.challenge !== null) {
    query.set("code_challenge", params.challenge ?? pkce().challenge);
    query.set("code_challenge_method", "S256");
  }
  if (params.resource !== null) {
    query.set("resource", params.resource ?? mcpResource());
  }
  const res = await fetch(
    `${server.baseUrl}/api/auth/oauth2/authorize?${query}`,
    {
      headers: fresh(cookie === undefined ? {} : { cookie }),
      redirect: "manual",
    },
  );
  const text = res.status === 302 ? "" : await res.text();
  const location =
    res.status === 302
      ? (res.headers.get("location") ?? "")
      : z
          .object({ url: z.string() })
          .parse(JSON.parse(text), { error: () => `${res.status} ${text}` })
          .url;
  return new URL(location, server.baseUrl);
}

function consentPost(
  cookie: string,
  body: Record<string, unknown>,
): Promise<Response> {
  return fetch(`${server.baseUrl}/api/auth/oauth2/consent`, {
    method: "POST",
    headers: fresh({
      cookie,
      origin: server.baseUrl,
      "content-type": "application/json",
    }),
    body: JSON.stringify(body),
  });
}

interface Granted {
  clientId: string;
  code: string;
  verifier: string;
  redirectUri: string;
  /** The `oauth_query` of the consent page. */
  oauthQuery: string;
}

/** Runs `ctxflow oauth-client <args>` against the test database, as an operator does. */
async function oauthCli(...args: string[]): Promise<string> {
  const { stdout } = await run(goBinaryPath(), ["oauth-client", ...args], {
    env: {
      ...process.env,
      CTXFLOW_DATABASE_URL: inject("appUrl"),
      CTXFLOW_BASE_URL: server.baseUrl,
    },
  });
  return stdout;
}

/** Publishes the metadata document of a CIMD client at the test seam of the server. */
async function publishCimd(clientId: string, redirectUris: string[]) {
  const res = await fetch(`${server.baseUrl}/api/_test/cimd-document`, {
    method: "POST",
    headers: { "content-type": "application/json", origin: server.baseUrl },
    body: JSON.stringify({
      clientId,
      document: {
        client_id: clientId,
        client_name: "CIMD app",
        redirect_uris: redirectUris,
        token_endpoint_auth_method: "none",
        grant_types: ["authorization_code", "refresh_token"],
        response_types: ["code"],
      },
    }),
  });
  expect(res.status).toBe(200);
}

/** True when the user of `cookie` belongs to more than one organization. */
async function hasSeveralOrganizations(cookie: string): Promise<boolean> {
  const token = decodeURIComponent(cookie.split("=")[1] ?? "").split(".")[0];
  const [row] = await admin<{ n: number }[]>`
    select count(*)::int as n from member
    where user_id = (select user_id from session where token = ${token ?? ""})`;
  return (row?.n ?? 0) > 1;
}

/**
 * Authorize + approve: returns the authorization code, before it is exchanged. A user with several
 * organizations first goes through the organization choice: `POST /oauth2/continue` with the query
 * of the consent page, then the consent with the query it returns. The organization is the active
 * organization of the session.
 */
async function grantCode(
  clientId: string,
  cookie: string,
  redirectUri: string = REDIRECT,
): Promise<Granted> {
  const { verifier, challenge } = pkce();
  const location = await authorizeLocation(
    { clientId, challenge, redirectUri },
    cookie,
  );
  let redirected = location;
  let oauthQuery = location.search.slice(1);
  if (location.pathname === "/oauth/consent") {
    if (await hasSeveralOrganizations(cookie)) {
      const chosen = await fetch(`${server.baseUrl}/api/auth/oauth2/continue`, {
        method: "POST",
        headers: fresh({
          cookie,
          origin: server.baseUrl,
          "content-type": "application/json",
        }),
        body: JSON.stringify({ postLogin: true, oauth_query: oauthQuery }),
      });
      expect(chosen.status, await chosen.clone().text()).toBe(200);
      const next = new URL(
        z.object({ url: z.string() }).parse(await chosen.json()).url,
        server.baseUrl,
      );
      expect(next.pathname).toBe("/oauth/consent");
      oauthQuery = next.search.slice(1);
    }
    const consent = await consentPost(cookie, {
      accept: true,
      oauth_query: oauthQuery,
    });
    expect(consent.status, await consent.clone().text()).toBe(200);
    redirected = new URL(
      z.object({ url: z.string() }).parse(await consent.json()).url,
    );
  }
  const code = redirected.searchParams.get("code") ?? "";
  expect(code, redirected.toString()).not.toBe("");
  return { clientId, code, verifier, redirectUri, oauthQuery };
}

function tokenRequest(form: Record<string, string>): Promise<Response> {
  return fetch(`${server.baseUrl}/api/auth/oauth2/token`, {
    method: "POST",
    headers: fresh({ "content-type": "application/x-www-form-urlencoded" }),
    body: new URLSearchParams(form),
  });
}

function exchange(
  granted: Granted,
  over: Record<string, string> = {},
): Promise<Response> {
  return tokenRequest({
    grant_type: "authorization_code",
    code: granted.code,
    redirect_uri: granted.redirectUri,
    client_id: granted.clientId,
    code_verifier: granted.verifier,
    resource: mcpResource(),
    ...over,
  });
}

/** The whole authorization code flow of a user: authorize, approve, exchange. */
async function connect(
  clientId: string,
  cookie: string,
  redirectUri: string = REDIRECT,
): Promise<Tokens & { granted: Granted }> {
  const granted = await grantCode(clientId, cookie, redirectUri);
  const res = await exchange(granted);
  expect(res.status, await res.clone().text()).toBe(200);
  return { ...tokensSchema.parse(await res.json()), granted };
}

function refreshGrant(
  clientId: string,
  refreshToken: string,
  extra: Record<string, string> = {},
): Promise<Response> {
  return tokenRequest({
    grant_type: "refresh_token",
    refresh_token: refreshToken,
    client_id: clientId,
    ...extra,
  });
}

function mcp(token: string, method = "tools/list", params: unknown = {}) {
  return fetch(mcpResource(), {
    method: "POST",
    headers: {
      "content-type": "application/json",
      accept: "application/json, text/event-stream",
      authorization: `Bearer ${token}`,
    },
    body: JSON.stringify({ jsonrpc: "2.0", id: 1, method, params }),
  });
}

/** One JSON-RPC call to the MCP endpoint, with a Bearer token or none. */
function rpc(token: string | undefined, method: string): Promise<Response> {
  return fetch(mcpResource(), {
    method: "POST",
    headers: {
      "content-type": "application/json",
      accept: "application/json, text/event-stream",
      ...(token === undefined ? {} : { authorization: `Bearer ${token}` }),
    },
    body: JSON.stringify({ jsonrpc: "2.0", id: 1, method, params: {} }),
  });
}

async function toolNames(token: string): Promise<string[]> {
  const res = await rpc(token, "tools/list");
  expect(res.status, await res.clone().text()).toBe(200);
  return z
    .object({
      result: z.object({ tools: z.array(z.object({ name: z.string() })) }),
    })
    .parse(await res.json())
    .result.tools.map((t) => t.name);
}

/** The REST API refuses an OAuth token: 401 `invalid_token`, and no pointer to OAuth. */
async function expectRestRefuses(token: string): Promise<void> {
  const res = await fetch(`${server.baseUrl}/api/v1/projects`, {
    headers: { authorization: `Bearer ${token}` },
  });
  expect(res.status).toBe(401);
  expect(res.headers.get("www-authenticate")).toBe(
    'Bearer error="invalid_token"',
  );
}

/** Ids of the projects `listProjects` returns to this OAuth token. */
async function projectsOf(token: string): Promise<string[]> {
  const res = await mcp(token, "tools/call", {
    name: "listProjects",
    arguments: {},
  });
  expect(res.status, await res.clone().text()).toBe(200);
  const body = z
    .object({
      result: z.object({ content: z.array(z.object({ text: z.string() })) }),
    })
    .parse(await res.json());
  return z
    .array(z.object({ id: z.string() }))
    .parse(JSON.parse(body.result.content[0]?.text ?? "null"))
    .map((p) => p.id);
}

function decodeJwt(token: string): {
  header: Record<string, unknown>;
  payload: Record<string, unknown>;
} {
  const [h = "", p = ""] = token.split(".");
  const parse = (s: string): Record<string, unknown> =>
    z
      .record(z.string(), z.unknown())
      .parse(JSON.parse(Buffer.from(s, "base64url").toString("utf8")));
  return { header: parse(h), payload: parse(p) };
}

const consentRows = (userId: string, clientId: string) =>
  admin<
    {
      id: string;
      reference_id: string | null;
      scopes: string[];
      resources: string[] | null;
      created_at: Date;
      updated_at: Date;
    }[]
  >`select id, reference_id, scopes, resources, created_at, updated_at from oauth_consent where user_id = ${userId} and client_id = ${clientId} order by reference_id`;

const refreshRows = (userId: string, clientId: string) =>
  admin<
    {
      id: string;
      reference_id: string | null;
      scopes: string[];
      resources: string[] | null;
      authorization_code_id: string | null;
      revoked: Date | null;
      rotated_at: Date | null;
      rotation_replay_expires_at: Date | null;
      expires_at: Date;
      created_at: Date;
    }[]
  >`select id, reference_id, scopes, resources, authorization_code_id, revoked, rotated_at, rotation_replay_expires_at, expires_at, created_at from oauth_refresh_token where user_id = ${userId} and client_id = ${clientId} order by created_at`;

/** Count of `verification` rows (authorization codes) whose payload names this user and client. */
async function codeRows(userId: string, clientId: string): Promise<number> {
  const [row] = await admin<{ n: number }[]>`
    select count(*)::int as n from verification
    where value like ${`%${userId}%`} and value like ${`%${clientId}%`}`;
  return row?.n ?? 0;
}

/** One digest of every OAuth row of an organization's members, to show a refused call changed none. */
async function oauthDigest(clientId: string): Promise<string> {
  const rows = await admin<{ doc: string }[]>`
    select doc from (
      select to_jsonb(c)::text as doc from oauth_consent c where client_id = ${clientId}
      union all select to_jsonb(r)::text from oauth_refresh_token r where client_id = ${clientId}
      union all select to_jsonb(k)::text from oauth_client k where client_id = ${clientId}
    ) q order by doc`;
  return createHash("sha256")
    .update(rows.map((r) => r.doc).join("\n"))
    .digest("hex");
}

const tenantTables = async (org: WorldOrg) =>
  snapshotTenant(admin, org.tenant.tenantId);

// ---- metadata documents -------------------------------------------------------------------------

describe("OAuth metadata documents (RFC 8414, RFC 9728)", () => {
  it("serves the authorization server metadata with its endpoints and a 5 minute cache", async () => {
    const res = await fetch(
      `${server.baseUrl}/.well-known/oauth-authorization-server`,
    );
    expect(res.status).toBe(200);
    expect(res.headers.get("cache-control")).toBe("public, max-age=300");
    const doc = z
      .object({
        issuer: z.string(),
        authorization_endpoint: z.string(),
        token_endpoint: z.string(),
        revocation_endpoint: z.string(),
        registration_endpoint: z.string(),
        code_challenge_methods_supported: z.array(z.string()),
        grant_types_supported: z.array(z.string()),
        scopes_supported: z.array(z.string()),
      })
      .parse(await res.json());
    expect(doc.issuer).toBe(`${server.baseUrl}/api/auth`);
    expect(doc.authorization_endpoint).toBe(
      `${server.baseUrl}/api/auth/oauth2/authorize`,
    );
    expect(doc.token_endpoint).toBe(`${server.baseUrl}/api/auth/oauth2/token`);
    expect(doc.revocation_endpoint).toBe(
      `${server.baseUrl}/api/auth/oauth2/revoke`,
    );
    expect(doc.code_challenge_methods_supported).toEqual(["S256"]);
    expect(doc.grant_types_supported).toEqual(
      expect.arrayContaining(["authorization_code", "refresh_token"]),
    );
    expect(doc.scopes_supported).toEqual(
      expect.arrayContaining(["mcp", "offline_access"]),
    );
  });

  it("serves the protected resource metadata with a 5 minute cache", async () => {
    const res = await fetch(
      `${server.baseUrl}/.well-known/oauth-protected-resource/api/v1/mcp`,
    );
    expect(res.status).toBe(200);
    expect(res.headers.get("cache-control")).toBe("public, max-age=300");
  });

  const wellKnown = [
    "/.well-known/oauth-authorization-server",
    "/.well-known/oauth-protected-resource",
  ];
  it.each(wellKnown)(
    "%s: HEAD is 200, other methods 405 with Allow",
    async (path) => {
      expect(
        (await fetch(`${server.baseUrl}${path}`, { method: "HEAD" })).status,
      ).toBe(200);
      for (const method of ["POST", "PUT", "DELETE"]) {
        const res = await fetch(`${server.baseUrl}${path}`, { method });
        expect(res.status, method).toBe(405);
        expect(res.headers.get("allow"), method).toBe("GET, HEAD");
      }
    },
  );

  it.each(wellKnown)("%s/unknown-path is 404", async (path) => {
    const res = await fetch(`${server.baseUrl}${path}/unknown-path`);
    expect(res.status).toBe(404);
  });

  it("with CTXFLOW_OAUTH=off: the documents are 404, a JWT-shaped bearer is 401 with no resource_metadata, DCR is closed", async () => {
    for (const path of [
      "/.well-known/oauth-authorization-server",
      "/.well-known/oauth-protected-resource",
      "/.well-known/oauth-protected-resource/api/v1/mcp",
    ]) {
      expect((await fetch(`${offServer.baseUrl}${path}`)).status, path).toBe(
        404,
      );
    }
    const res = await fetch(`${offServer.baseUrl}/api/v1/mcp`, {
      method: "POST",
      headers: {
        "content-type": "application/json",
        accept: "application/json, text/event-stream",
        authorization: "Bearer aaa.bbb.ccc",
      },
      body: JSON.stringify({ jsonrpc: "2.0", id: 1, method: "tools/list" }),
    });
    expect(res.status).toBe(401);
    expect(res.headers.get("www-authenticate") ?? "").not.toContain(
      "resource_metadata",
    );
    expect(
      (await register({ redirect_uris: [REDIRECT] }, offServer)).status,
    ).toBe(404);
  });

  it("with CTXFLOW_OAUTH_DCR=off: the registration endpoint is closed and not advertised", async () => {
    const doc = z
      .record(z.string(), z.unknown())
      .parse(
        await (
          await fetch(
            `${noDcrServer.baseUrl}/.well-known/oauth-authorization-server`,
          )
        ).json(),
      );
    expect(doc).not.toHaveProperty("registration_endpoint");
    const marker = `closed-${randomUUID()}`;
    const res = await register(
      { client_name: marker, redirect_uris: [REDIRECT] },
      noDcrServer,
    );
    expect(res.status).toBe(404);
    const [stored] = await admin<
      { n: number }[]
    >`select count(*)::int as n from oauth_client where name = ${marker}`;
    expect(stored?.n).toBe(0);
  });
});

// ---- client registration -----------------------------------------------------------------------

describe("dynamic client registration (RFC 7591)", () => {
  it("lifecycle: registers a public client, stores it as given and reads it back on the consent screen", async () => {
    const name = `dcr-${randomUUID()}`;
    const res = await register({
      client_name: name,
      redirect_uris: [REDIRECT, "https://claude.ai/api/mcp/auth_callback"],
      token_endpoint_auth_method: "none",
      grant_types: ["authorization_code", "refresh_token"],
      response_types: ["code"],
      // A client cannot claim to be a CLI client: `metadata` is dropped.
      metadata: { registration: "cli" },
    });
    expect(res.status).toBe(201);
    const body = registrationSchema.parse(await res.json());
    expect(body.token_endpoint_auth_method).toBe("none");
    expect(body.scope).toBe("mcp offline_access");
    expect(body).not.toHaveProperty("client_secret");

    const [row] = await admin<
      {
        client_secret: string | null;
        token_endpoint_auth_method: string | null;
        grant_types: string[] | null;
        response_types: string[] | null;
        redirect_uris: string[];
        scopes: string[] | null;
        require_pkce: boolean | null;
        client_discovery_id: string | null;
        metadata: unknown;
        disabled: boolean | null;
        application_type: string | null;
        name: string | null;
        created_at: Date | null;
      }[]
    >`select client_secret, token_endpoint_auth_method, grant_types, response_types, redirect_uris, scopes, require_pkce, client_discovery_id, metadata, disabled, application_type, name, created_at from oauth_client where client_id = ${body.client_id}`;
    expect(row).toMatchObject({
      client_secret: null,
      token_endpoint_auth_method: "none",
      grant_types: ["authorization_code", "refresh_token"],
      response_types: ["code"],
      redirect_uris: [REDIRECT, "https://claude.ai/api/mcp/auth_callback"],
      scopes: ["mcp", "offline_access"],
      require_pkce: null,
      client_discovery_id: null,
      disabled: false,
      name,
    });
    expect(row?.metadata ?? null).toBeNull();
    expect(row?.created_at).not.toBeNull();
    const [links] = await admin<
      { n: number }[]
    >`select count(*)::int as n from oauth_client_resource where client_id = ${body.client_id} and resource_id = ${mcpResource()}`;
    expect(links?.n).toBe(1);
    // No consent and no token exist yet.
    const [grants] = await admin<
      { n: number }[]
    >`select (select count(*) from oauth_consent where client_id = ${body.client_id})::int + (select count(*) from oauth_refresh_token where client_id = ${body.client_id})::int as n`;
    expect(grants?.n).toBe(0);

    // Read back through the consent screen.
    const read = await api(
      server,
      { cookie: world.A.cookies.owner },
      "GET",
      `/api/v1/oauth/consent-client?clientId=${encodeURIComponent(body.client_id)}`,
    );
    expect(read.status).toBe(200);
    expect(consentClientSchema.parse(read.body)).toMatchObject({
      clientId: body.client_id,
      name,
      origin: "dcr",
      host: null,
      redirectsBound: true,
    });
  });

  const refused: {
    name: string;
    body: Record<string, unknown>;
    error: string;
  }[] = [
    {
      name: "no redirect address",
      body: { redirect_uris: [] },
      error: "invalid_redirect_uri",
    },
    {
      name: "six redirect addresses",
      body: {
        redirect_uris: Array.from(
          { length: 6 },
          (_, i) => `http://127.0.0.1:${9000 + i}/cb`,
        ),
      },
      error: "invalid_redirect_uri",
    },
    {
      name: "a redirect address with a fragment",
      body: { redirect_uris: ["http://127.0.0.1:8123/cb#frag"] },
      error: "invalid_redirect_uri",
    },
    {
      name: "a redirect address with credentials",
      body: { redirect_uris: ["https://user:pw@claude.ai/cb"] },
      error: "invalid_redirect_uri",
    },
    {
      name: "plain http on a host that is not loopback",
      body: { redirect_uris: ["http://claude.ai/cb"] },
      error: "invalid_redirect_uri",
    },
    {
      name: "https on an allowed host at a non-default port",
      body: { redirect_uris: ["https://claude.ai:8443/cb"] },
      error: "invalid_redirect_uri",
    },
    {
      name: "a grant type the server does not allow",
      body: { redirect_uris: [REDIRECT], grant_types: ["password"] },
      error: "invalid_client_metadata",
    },
    {
      name: "key material (jwks)",
      body: { redirect_uris: [REDIRECT], jwks: { keys: [] } },
      error: "invalid_client_metadata",
    },
    {
      name: "a confidential client",
      body: {
        redirect_uris: [REDIRECT],
        token_endpoint_auth_method: "client_secret_post",
      },
      error: "invalid_client_metadata",
    },
  ];
  it.each(refused)(
    "refuses $name with 400 $error and stores no client",
    async (row) => {
      const marker = `refused-${randomUUID()}`;
      const res = await register({ client_name: marker, ...row.body });
      expect(res.status, await res.clone().text()).toBe(400);
      expect(oauthErrorSchema.parse(await res.json()).error).toBe(row.error);
      const [stored] = await admin<
        { n: number }[]
      >`select count(*)::int as n from oauth_client where name = ${marker}`;
      expect(stored?.n).toBe(0);
    },
  );
});

// ---- authorize ----------------------------------------------------------------------------------

describe("authorize (GET /api/auth/oauth2/authorize)", () => {
  let clientId = "";
  beforeAll(async () => {
    clientId = await registerClient(`authorize-${randomUUID()}`);
  });

  const refusals: {
    name: string;
    params: Partial<AuthorizeParams>;
    expect: { path?: string; error: string };
  }[] = [
    {
      name: "a redirect address the client did not register",
      params: { redirectUri: "http://127.0.0.1:1/other" },
      expect: { path: "/api/auth/error", error: "invalid_redirect" },
    },
    {
      name: "no PKCE challenge",
      params: { challenge: null },
      expect: { error: "invalid_request" },
    },
    {
      name: "a scope the client does not have",
      params: { scope: "mcp admin" },
      expect: { error: "invalid_scope" },
    },
    {
      name: "a resource that is not registered",
      params: { resource: "https://unknown.example.com/api" },
      expect: { error: "invalid_target" },
    },
  ];
  it.each(refusals)(
    "refuses $name and persists no code or consent",
    async (row) => {
      const user = world.A.userIds.member;
      const before = await tenantTables(world.A);
      const location = await authorizeLocation(
        { clientId, ...row.params },
        world.A.cookies.member,
      );
      if (row.expect.path !== undefined) {
        expect(location.pathname).toBe(row.expect.path);
      } else {
        expect(`${location.origin}${location.pathname}`).toBe(REDIRECT);
      }
      expect(location.searchParams.get("error")).toBe(row.expect.error);
      expect(await codeRows(user, clientId)).toBe(0);
      expect(await consentRows(user, clientId)).toHaveLength(0);
      expect(await tenantTables(world.A)).toEqual(before);
    },
  );

  it("refuses an unknown client on the error page", async () => {
    const location = await authorizeLocation(
      { clientId: `unknown-${randomUUID()}` },
      world.A.cookies.member,
    );
    expect(location.pathname).toBe("/api/auth/error");
    expect(location.searchParams.get("error")).toBe("invalid_client");
  });

  it("sends a user with no session to the login page", async () => {
    const location = await authorizeLocation({ clientId }, undefined);
    expect(location.pathname).toBe("/login");
  });
});

// ---- consent, token, refresh ---------------------------------------------------------------------

describe("consent and token: the authorization code flow, side effects at each step", () => {
  let clientId = "";
  beforeAll(async () => {
    clientId = await registerClient(`flow-${randomUUID()}`);
  });

  it("lifecycle: authorize shows the consent page, accept records the consent and a code, the token exchange consumes it and issues the refresh token", async () => {
    const org = world.A;
    const userId = org.userIds.viewer;
    const cookie = org.cookies.viewer;
    const { verifier, challenge } = pkce();

    const location = await authorizeLocation({ clientId, challenge }, cookie);
    expect(location.pathname).toBe("/oauth/consent");
    // Authorize alone writes no consent and no code.
    expect(await consentRows(userId, clientId)).toHaveLength(0);
    expect(await codeRows(userId, clientId)).toBe(0);

    const consent = await consentPost(cookie, {
      accept: true,
      oauth_query: location.search.slice(1),
    });
    expect(consent.status).toBe(200);
    const redirect = new URL(
      z
        .object({ redirect: z.boolean().optional(), url: z.string() })
        .parse(await consent.json()).url,
    );
    expect(`${redirect.origin}${redirect.pathname}`).toBe(REDIRECT);
    expect(redirect.searchParams.get("state")).toBe("s-1");
    const code = redirect.searchParams.get("code") ?? "";
    expect(code).not.toBe("");

    // Side effects of the accept: one consent for the org, one code that lives 10 minutes.
    const [consentRow, ...others] = await consentRows(userId, clientId);
    expect(others).toHaveLength(0);
    expect(consentRow).toMatchObject({
      reference_id: org.tenant.tenantId,
      resources: [mcpResource()],
    });
    expect(consentRow?.scopes.slice().sort()).toEqual([
      "mcp",
      "offline_access",
    ]);
    expect(consentRow?.created_at.getTime()).toBe(
      consentRow?.updated_at.getTime(),
    );
    const [verification] = await admin<{ ttl: number }[]>`
      select extract(epoch from (expires_at - now()))::float as ttl from verification
      where value like ${`%${userId}%`} and value like ${`%${clientId}%`}`;
    expect(verification?.ttl ?? 0).toBeGreaterThan(540);
    expect(verification?.ttl ?? 0).toBeLessThanOrEqual(600);
    expect(await refreshRows(userId, clientId)).toHaveLength(0);

    // Exchange the code.
    const granted: Granted = {
      clientId,
      code,
      verifier,
      redirectUri: REDIRECT,
      oauthQuery: location.search.slice(1),
    };
    const res = await exchange(granted);
    expect(res.status).toBe(200);
    const tokens = tokensSchema.parse(await res.json());
    expect(tokens).toMatchObject({ token_type: "Bearer", expires_in: 900 });
    expect(tokens.scope?.split(" ").sort()).toEqual(["mcp", "offline_access"]);
    const jwt = decodeJwt(tokens.access_token);
    expect(jwt.header).toMatchObject({ alg: "EdDSA", typ: "at+jwt" });
    expect(jwt.payload).toMatchObject({
      iss: `${server.baseUrl}/api/auth`,
      aud: mcpResource(),
      azp: clientId,
      sub: userId,
      org: org.tenant.tenantId,
    });
    expect(String(jwt.payload.scope).split(" ")).toContain("mcp");
    expect(Number(jwt.payload.exp) - Number(jwt.payload.iat)).toBe(900);

    // Side effects of the exchange: the code is gone, one refresh row with the grant of the consent.
    expect(await codeRows(userId, clientId)).toBe(0);
    const [refreshRow, ...more] = await refreshRows(userId, clientId);
    expect(more).toHaveLength(0);
    expect(refreshRow).toMatchObject({
      reference_id: org.tenant.tenantId,
      resources: [mcpResource()],
      revoked: null,
      rotated_at: null,
    });
    expect(refreshRow?.authorization_code_id).not.toBeNull();
    expect(refreshRow?.scopes).toContain("offline_access");
    const days =
      ((refreshRow?.expires_at.getTime() ?? 0) -
        (refreshRow?.created_at.getTime() ?? 0)) /
      86_400_000;
    expect(Math.round(days)).toBe(30);
    // No opaque access token: the access token is a JWT.
    const [opaque] = await admin<
      { n: number }[]
    >`select count(*)::int as n from oauth_access_token where client_id = ${clientId} and user_id = ${userId}`;
    expect(opaque?.n).toBe(0);
    // The consent is untouched by the exchange.
    expect((await consentRows(userId, clientId))[0]?.updated_at).toEqual(
      consentRow?.updated_at,
    );

    // Read back: the connected apps list, and the token on the MCP endpoint (this org only).
    const list = await api(
      server,
      { cookie },
      "GET",
      "/api/v1/account/oauth-consents",
    );
    expect(list.status).toBe(200);
    const apps = connectedAppsSchema.parse(list.body);
    expect(apps).toHaveLength(1);
    expect(apps[0]).toMatchObject({
      id: consentRow?.id,
      origin: "dcr",
      host: null,
      redirectsBound: true,
      organizationId: org.tenant.tenantId,
    });
    expect(Date.parse(apps[0]?.approvedAt ?? "")).toBe(
      consentRow?.created_at.getTime(),
    );
    expect(apps[0]?.lastUsedAt).not.toBeNull();
    expect(await projectsOf(tokens.access_token)).toEqual([
      org.tenant.projectId,
    ]);

    // A second authorize finds the consent and skips the page; the consent row is the same row.
    const again = await authorizeLocation({ clientId }, cookie);
    expect(again.pathname).not.toBe("/oauth/consent");
    expect(again.searchParams.get("code")).not.toBeNull();
    expect(await consentRows(userId, clientId)).toHaveLength(1);
  });

  it("deny redirects with access_denied and the state, and writes no consent and no code", async () => {
    const userId = world.A.userIds.admin;
    const cookie = world.A.cookies.admin;
    const location = await authorizeLocation({ clientId }, cookie);
    const denied = await consentPost(cookie, {
      accept: false,
      oauth_query: location.search.slice(1),
    });
    expect(denied.status).toBe(200);
    const url = new URL(
      z.object({ url: z.string() }).parse(await denied.json()).url,
    );
    expect(`${url.origin}${url.pathname}`).toBe(REDIRECT);
    expect(url.searchParams.get("error")).toBe("access_denied");
    expect(url.searchParams.get("state")).toBe("s-1");
    expect(await consentRows(userId, clientId)).toHaveLength(0);
    expect(await codeRows(userId, clientId)).toBe(0);
  });

  it("refuses a consent that asks for a scope the authorize request did not carry", async () => {
    const userId = world.A.userIds.admin;
    const cookie = world.A.cookies.admin;
    const location = await authorizeLocation(
      { clientId, scope: "mcp" },
      cookie,
    );
    const res = await consentPost(cookie, {
      accept: true,
      scope: "mcp offline_access",
      oauth_query: location.search.slice(1),
    });
    expect(res.status).toBe(400);
    expect(oauthErrorSchema.parse(await res.json()).error).toBe(
      "invalid_request",
    );
    expect(await consentRows(userId, clientId)).toHaveLength(0);
    expect(await codeRows(userId, clientId)).toBe(0);
  });

  const tokenRefusals: {
    name: string;
    over: Record<string, string>;
    status: number;
    error: string;
  }[] = [
    {
      name: "a wrong PKCE verifier",
      over: { code_verifier: randomBytes(32).toString("base64url") },
      status: 400,
      error: "invalid_grant",
    },
    {
      name: "a redirect address that differs from the authorize request",
      over: { redirect_uri: "http://127.0.0.1:8123/other" },
      status: 400,
      error: "invalid_grant",
    },
    {
      name: "no code verifier",
      over: { code_verifier: "" },
      status: 400,
      error: "invalid_request",
    },
    {
      name: "an unknown grant type",
      over: { grant_type: "password" },
      status: 400,
      error: "unsupported_grant_type",
    },
    {
      name: "an unknown client",
      over: { client_id: "no-such-client" },
      // RFC 6749 5.2: 401 only when the client authenticated with an Authorization header.
      status: 400,
      error: "invalid_client",
    },
  ];
  it.each(tokenRefusals)(
    "token request with $name is refused as $error and issues no token",
    async (row) => {
      const userId = world.B.userIds.member;
      const cookie = world.B.cookies.member;
      const granted = await grantCode(clientId, cookie);
      const res = await exchange(granted, row.over);
      expect(await refreshRows(userId, clientId)).toHaveLength(0);
      expect(res.status).toBe(row.status);
      expect(oauthErrorSchema.parse(await res.json()).error).toBe(row.error);
    },
  );

  it("a code used twice is refused as invalid_grant and everything the first use issued is revoked", async () => {
    const userId = world.B.userIds.admin;
    const cookie = world.B.cookies.admin;
    const granted = await grantCode(clientId, cookie);
    const first = await exchange(granted);
    expect(first.status).toBe(200);
    const tokens = tokensSchema.parse(await first.json());
    expect(await refreshRows(userId, clientId)).toHaveLength(1);

    const replay = await exchange(granted);
    expect(replay.status).toBe(400);
    expect(oauthErrorSchema.parse(await replay.json()).error).toBe(
      "invalid_grant",
    );
    // The refresh token of the first use is deleted: refreshing it fails.
    expect(await refreshRows(userId, clientId)).toHaveLength(0);
    const refreshed = await refreshGrant(clientId, tokens.refresh_token ?? "");
    expect(refreshed.status).toBe(400);
    expect(oauthErrorSchema.parse(await refreshed.json()).error).toBe(
      "invalid_grant",
    );
    // The consent is untouched.
    expect(await consentRows(userId, clientId)).toHaveLength(1);
  });
});

describe("refresh token grant: rotation, replay window and reuse", () => {
  let clientId = "";
  let otherClientId = "";
  beforeAll(async () => {
    clientId = await registerClient(`refresh-${randomUUID()}`);
    otherClientId = await registerClient(`refresh-other-${randomUUID()}`);
  });

  it("lifecycle: rotates the token, answers a replay inside 30 s with the same tokens, and revokes every grant of the user and client on a reuse after the window", async () => {
    const userId = twoOrgUserId;
    // The same user holds a grant in each of two organizations for this client.
    const inA = await connect(clientId, twoOrgCookieA);
    const inB = await connect(clientId, twoOrgCookieB);
    expect(await consentRows(userId, clientId)).toHaveLength(2);
    const [oldRow] = (await refreshRows(userId, clientId)).filter(
      (r) => r.reference_id === world.A.tenant.tenantId,
    );

    const first = await refreshGrant(clientId, inA.refresh_token ?? "");
    expect(first.status, await first.clone().text()).toBe(200);
    const rotated = tokensSchema.parse(await first.json());
    expect(rotated.expires_in).toBe(900);
    expect(rotated.refresh_token).not.toBe(inA.refresh_token);
    expect(rotated.access_token).not.toBe(inA.access_token);

    const rows = (await refreshRows(userId, clientId)).filter(
      (r) => r.reference_id === world.A.tenant.tenantId,
    );
    expect(rows).toHaveLength(2);
    const old = rows.find((r) => r.id === oldRow?.id);
    const next = rows.find((r) => r.id !== oldRow?.id);
    expect(old?.revoked).not.toBeNull();
    expect(old?.rotated_at).not.toBeNull();
    const windowSeconds =
      ((old?.rotation_replay_expires_at?.getTime() ?? 0) -
        (old?.rotated_at?.getTime() ?? 0)) /
      1000;
    expect(Math.round(windowSeconds)).toBe(30);
    expect(next).toMatchObject({
      revoked: null,
      reference_id: world.A.tenant.tenantId,
      resources: [mcpResource()],
    });
    expect(next?.scopes).toEqual(oldRow?.scopes);
    expect(await projectsOf(rotated.access_token)).toEqual([
      world.A.tenant.projectId,
    ]);

    // A replay inside the window gives the same refresh token.
    const replay = await refreshGrant(clientId, inA.refresh_token ?? "");
    expect(replay.status).toBe(200);
    expect(tokensSchema.parse(await replay.json()).refresh_token).toBe(
      rotated.refresh_token,
    );

    // Past the window (state set by SQL: the window is 30 s of wall clock), a reuse is refused and
    // the grants of the user for this client are deleted in every organization.
    await admin`update oauth_refresh_token set rotation_replay_expires_at = now() - interval '1 second' where id = ${oldRow?.id ?? ""}`;
    const reuse = await refreshGrant(clientId, inA.refresh_token ?? "");
    expect(reuse.status).toBe(400);
    expect(oauthErrorSchema.parse(await reuse.json()).error).toBe(
      "invalid_grant",
    );
    expect(await refreshRows(userId, clientId)).toHaveLength(0);
    for (const token of [rotated.refresh_token, inB.refresh_token]) {
      const dead = await refreshGrant(clientId, token ?? "");
      expect(dead.status).toBe(400);
    }
    // The consents stay: the user can connect again without the page.
    expect(await consentRows(userId, clientId)).toHaveLength(2);
  });

  const refusals: {
    name: string;
    form: (t: Tokens) => Record<string, string>;
    error: string;
  }[] = [
    {
      name: "a scope the token does not have",
      form: (t) => ({
        grant_type: "refresh_token",
        refresh_token: t.refresh_token ?? "",
        client_id: clientId,
        scope: "mcp admin",
      }),
      error: "invalid_scope",
    },
    {
      name: "another client's id",
      form: (t) => ({
        grant_type: "refresh_token",
        refresh_token: t.refresh_token ?? "",
        client_id: otherClientId,
      }),
      error: "invalid_grant",
    },
    {
      name: "no refresh token",
      form: () => ({ grant_type: "refresh_token", client_id: clientId }),
      error: "invalid_request",
    },
    {
      name: "a resource the token does not carry",
      form: (t) => ({
        grant_type: "refresh_token",
        refresh_token: t.refresh_token ?? "",
        client_id: clientId,
        resource: "https://unknown.example.com/api",
      }),
      error: "invalid_target",
    },
  ];
  it.each(refusals)(
    "refuses $name as $error and changes no row",
    async (row) => {
      const tokens = await connect(clientId, world.B.cookies.viewer);
      const before = await oauthDigest(clientId);
      const res = await tokenRequest(row.form(tokens));
      expect(res.status).toBe(400);
      expect(oauthErrorSchema.parse(await res.json()).error).toBe(row.error);
      expect(await oauthDigest(clientId)).toBe(before);
    },
  );
});

describe("revoke endpoint (RFC 7009)", () => {
  let clientId = "";
  beforeAll(async () => {
    clientId = await registerClient(`revoke-${randomUUID()}`);
  });
  const revoke = (form: Record<string, string>): Promise<Response> =>
    fetch(`${server.baseUrl}/api/auth/oauth2/revoke`, {
      method: "POST",
      headers: fresh({
        "content-type": "application/x-www-form-urlencoded",
      }),
      body: new URLSearchParams(form),
    });

  it("lifecycle: revokes a refresh token (row kept, marked revoked), refuses a second revoke, and a refresh is invalid_grant; the access token still works", async () => {
    const userId = world.A.userIds.member;
    const tokens = await connect(clientId, world.A.cookies.member);
    // A second grant of the same user and client: the family that a repeated revoke invalidates.
    const sibling = await connect(clientId, world.A.cookies.member);
    const res = await revoke({
      token: tokens.refresh_token ?? "",
      client_id: clientId,
      token_type_hint: "refresh_token",
    });
    expect(res.status, await res.clone().text()).toBe(200);
    const [row] = await refreshRows(userId, clientId);
    expect(row?.revoked).not.toBeNull();
    // Consent unchanged; the JWT cannot be revoked server side.
    expect(await consentRows(userId, clientId)).toHaveLength(1);
    expect((await mcp(tokens.access_token)).status).toBe(200);
    // The sibling grant is untouched by the first revoke.
    expect(
      (await refreshRows(userId, clientId)).filter((r) => r.revoked !== null),
    ).toHaveLength(1);
    // Read back: refresh is refused.
    const refreshed = await refreshGrant(clientId, tokens.refresh_token ?? "");
    expect(refreshed.status).toBe(400);
    expect(oauthErrorSchema.parse(await refreshed.json()).error).toBe(
      "invalid_grant",
    );
    // A second revoke of the same token is refused.
    const again = await revoke({
      token: tokens.refresh_token ?? "",
      client_id: clientId,
      token_type_hint: "refresh_token",
    });
    expect(again.status).toBe(400);
    expect(oauthErrorSchema.parse(await again.json()).error).toBe(
      "invalid_request",
    );
    // The repeated revoke invalidated the family of (client, user): the sibling grant is dead too.
    const siblingRefresh = await refreshGrant(
      clientId,
      sibling.refresh_token ?? "",
    );
    expect(siblingRefresh.status).toBe(400);
    expect(oauthErrorSchema.parse(await siblingRefresh.json()).error).toBe(
      "invalid_grant",
    );
  });

  it("answers 200 and changes nothing for a token that belongs to another client", async () => {
    const other = await registerClient(`revoke-other-${randomUUID()}`);
    const tokens = await connect(other, world.B.cookies.owner);
    const before = await oauthDigest(other);
    const res = await revoke({
      token: tokens.refresh_token ?? "",
      client_id: clientId,
      token_type_hint: "refresh_token",
    });
    expect(res.status).toBe(200);
    expect(await oauthDigest(other)).toBe(before);
    expect((await refreshGrant(other, tokens.refresh_token ?? "")).status).toBe(
      200,
    );
  });

  it("refuses to revoke a JWT access token and an unknown token, and changes no row", async () => {
    const tokens = await connect(clientId, world.A.cookies.viewer);
    const before = await oauthDigest(clientId);
    const jwt = await revoke({
      token: tokens.access_token,
      client_id: clientId,
      token_type_hint: "access_token",
    });
    expect(jwt.status).toBe(400);
    expect(oauthErrorSchema.parse(await jwt.json()).error).toBe(
      "unsupported_token_type",
    );
    const unknown = await revoke({
      token: randomBytes(24).toString("base64url"),
      client_id: clientId,
      token_type_hint: "refresh_token",
    });
    expect(unknown.status).toBe(400);
    expect(oauthErrorSchema.parse(await unknown.json()).error).toBe(
      "invalid_request",
    );
    expect(await oauthDigest(clientId)).toBe(before);
  });
});

// ---- CIMD ---------------------------------------------------------------------------------------

describe("CIMD clients (client_id is a URL)", () => {
  it("registers on first use, shows the host of its client_id, and flags a redirect outside that origin without blocking it", async () => {
    const bound = `https://cimd.example.com/${randomUUID()}.json`;
    const unbound = `https://cimd.example.com/${randomUUID()}.json`;
    await publishCimd(bound, [REDIRECT, "https://cimd.example.com/callback"]);
    await publishCimd(unbound, ["https://claude.ai/api/mcp/auth_callback"]);
    const cookie = world.A.cookies.admin;

    expect(
      (await admin`select 1 from oauth_client where client_id = ${bound}`)
        .length,
    ).toBe(0);
    const bLoc = await authorizeLocation({ clientId: bound }, cookie);
    expect(bLoc.pathname).toBe("/oauth/consent");
    const uLoc = await authorizeLocation(
      {
        clientId: unbound,
        redirectUri: "https://claude.ai/api/mcp/auth_callback",
      },
      cookie,
    );
    expect(uLoc.pathname).toBe("/oauth/consent");
    const rows = await admin<
      { client_id: string; client_discovery_id: string | null }[]
    >`select client_id, client_discovery_id from oauth_client where client_id in ${admin([bound, unbound])}`;
    expect(rows).toHaveLength(2);
    expect(rows.every((r) => r.client_discovery_id === "cimd")).toBe(true);

    const read = async (id: string, redirectUri?: string) => {
      const query = new URLSearchParams({ clientId: id });
      if (redirectUri !== undefined) query.set("redirectUri", redirectUri);
      const res = await api(
        server,
        { cookie },
        "GET",
        `/api/v1/oauth/consent-client?${query}`,
      );
      expect(res.status).toBe(200);
      return consentClientSchema.parse(res.body);
    };
    expect(await read(bound)).toMatchObject({
      origin: "cimd",
      host: "cimd.example.com",
      redirectsBound: true,
      redirectUriRegistered: true,
      name: "CIMD app",
    });
    expect(await read(unbound)).toMatchObject({
      origin: "cimd",
      host: "cimd.example.com",
      redirectsBound: false,
    });
    expect(await read(bound, "http://127.0.0.1:1/unregistered")).toMatchObject({
      redirectUriRegistered: false,
    });

    // The client completes the flow and its token works on the MCP endpoint.
    const tokens = await connect(bound, cookie);
    expect(await toolNames(tokens.access_token)).toHaveLength(29);
  });

  it("refuses a client_id URL that publishes no metadata document as 400 invalid_client", async () => {
    const missing = `https://cimd.example.com/${randomUUID()}-missing.json`;
    const query = new URLSearchParams({
      response_type: "code",
      client_id: missing,
      redirect_uri: REDIRECT,
      scope: "mcp",
      code_challenge: pkce().challenge,
      code_challenge_method: "S256",
      resource: mcpResource(),
    });
    const res = await fetch(
      `${server.baseUrl}/api/auth/oauth2/authorize?${query}`,
      { headers: fresh({ cookie: world.A.cookies.admin }), redirect: "manual" },
    );
    expect(res.status).toBe(400);
    expect(oauthErrorSchema.parse(await res.json()).error).toBe(
      "invalid_client",
    );
    expect(
      (await admin`select 1 from oauth_client where client_id = ${missing}`)
        .length,
    ).toBe(0);
  });
});

// ---- consent client read ------------------------------------------------------------------------

describe("consent client read (GET /api/v1/oauth/consent-client)", () => {
  let clientId = "";
  beforeAll(async () => {
    clientId = await registerClient(`consent-client-${randomUUID()}`);
  });
  const get = (cookie: string | undefined, query: string) =>
    fetch(`${server.baseUrl}/api/v1/oauth/consent-client?${query}`, {
      headers: cookie === undefined ? {} : { cookie },
    });

  it("returns the client, whether the redirect is registered and the caller's organizations with roles, sorted by name", async () => {
    const res = await get(
      twoOrgCookieA,
      `clientId=${encodeURIComponent(clientId)}&redirectUri=${encodeURIComponent(REDIRECT)}`,
    );
    expect(res.status).toBe(200);
    const body = consentClientSchema.parse(await res.json());
    expect(body).toMatchObject({
      clientId,
      origin: "dcr",
      redirectUriRegistered: true,
    });
    const roles = new Map(body.organizations.map((o) => [o.id, o.role]));
    expect(roles.get(world.A.tenant.tenantId)).toBe("member");
    expect(roles.get(world.B.tenant.tenantId)).toBe("member");
    const names = body.organizations.map((o) => o.name);
    expect(names).toEqual([...names].sort((a, b) => a.localeCompare(b)));

    const unregistered = consentClientSchema.parse(
      await (
        await get(
          world.A.cookies.owner,
          `clientId=${encodeURIComponent(clientId)}&redirectUri=${encodeURIComponent("http://127.0.0.1:1/x")}`,
        )
      ).json(),
    );
    expect(unregistered.redirectUriRegistered).toBe(false);
    const none = consentClientSchema.parse(
      await (
        await get(
          world.A.cookies.owner,
          `clientId=${encodeURIComponent(clientId)}`,
        )
      ).json(),
    );
    expect(none.redirectUriRegistered).toBe(true);
  });

  it("lists only the organizations of the caller: a viewer of B does not see A", async () => {
    const res = await get(
      world.B.cookies.viewer,
      `clientId=${encodeURIComponent(clientId)}`,
    );
    const body = consentClientSchema.parse(await res.json());
    expect(body.organizations.map((o) => o.id)).toEqual([
      world.B.tenant.tenantId,
    ]);
    expect(body.organizations[0]?.role).toBe("viewer");
  });

  const errors: {
    name: string;
    query: () => string;
    cookie: () => string | undefined;
    status: number;
    code: string;
  }[] = [
    {
      name: "no session",
      query: () => `clientId=${clientId}`,
      cookie: () => undefined,
      status: 401,
      code: "UNAUTHORIZED",
    },
    {
      name: "an unknown client",
      query: () => "clientId=no-such-client",
      cookie: () => world.A.cookies.owner,
      status: 404,
      code: "NOT_FOUND",
    },
    {
      name: "no clientId",
      query: () => "",
      cookie: () => world.A.cookies.owner,
      status: 400,
      code: "VALIDATION",
    },
    {
      name: "a clientId over 2048 characters",
      query: () => `clientId=${"x".repeat(2049)}`,
      cookie: () => world.A.cookies.owner,
      status: 400,
      code: "VALIDATION",
    },
  ];
  it.each(errors)(
    "answers $status $code for $name and changes nothing",
    async (row) => {
      const before = await tenantTables(world.A);
      const res = await get(row.cookie(), row.query());
      expect(res.status).toBe(row.status);
      expect(errorSchema.parse(await res.json()).code).toBe(row.code);
      expect(await tenantTables(world.A)).toEqual(before);
    },
  );

  it("is session only: service keys and personal tokens get 401", async () => {
    for (const { name, credential } of apiCredentials(world.A)) {
      if ("cookie" in credential) continue;
      const res = await api(
        server,
        credential,
        "GET",
        `/api/v1/oauth/consent-client?clientId=${clientId}`,
      );
      expect(res.status, name).toBe(401);
    }
  });

  it("answers 404 for a disabled client, while its consents stay listed and its token stops", async () => {
    const disabledId = await registerClient(`disabled-${randomUUID()}`);
    const cookie = world.B.cookies.admin;
    const tokens = await connect(disabledId, cookie);
    expect((await mcp(tokens.access_token)).status).toBe(200);
    await oauthCli("disable", disabledId);
    const [flag] = await admin<
      { disabled: boolean | null }[]
    >`select disabled from oauth_client where client_id = ${disabledId}`;
    expect(flag?.disabled).toBe(true);
    const res = await get(cookie, `clientId=${disabledId}`);
    expect(res.status).toBe(404);
    expect((await mcp(tokens.access_token)).status).toBe(401);
    const list = connectedAppsSchema.parse(
      (await api(server, { cookie }, "GET", "/api/v1/account/oauth-consents"))
        .body,
    );
    expect(list.some((app) => app.clientName.startsWith("disabled-"))).toBe(
      true,
    );
  });
});

// ---- consents list and revoke -------------------------------------------------------------------

describe("connected apps: list and revoke (oauth.consents)", () => {
  let clientId = "";
  beforeAll(async () => {
    clientId = await registerClient(`apps-${randomUUID()}`);
  });
  const oauthDigestOf = async (
    userId: string,
    client: string,
  ): Promise<string> => {
    const rows = await admin<{ doc: string }[]>`
      select doc from (
        select to_jsonb(c)::text as doc from oauth_consent c where client_id = ${client} and user_id = ${userId}
        union all select to_jsonb(r)::text from oauth_refresh_token r where client_id = ${client} and user_id = ${userId}
      ) q order by doc`;
    return createHash("sha256")
      .update(rows.map((r) => r.doc).join("\n"))
      .digest("hex");
  };

  const list = async (cookie: string) => {
    const res = await api(
      server,
      { cookie },
      "GET",
      "/api/v1/account/oauth-consents",
    );
    expect(res.status).toBe(200);
    return connectedAppsSchema.parse(res.body);
  };
  const revoke = (cookie: string, id: string) =>
    sendJson(
      server,
      cookie,
      "POST",
      `/api/v1/account/oauth-consents/${encodeURIComponent(id)}/revoke`,
      {},
    );

  it("lifecycle: lists the caller's grants of every organization newest first, and revoking one ends that grant only", async () => {
    const userId = twoOrgUserId;
    const cookieA = twoOrgCookieA;
    const tokA = await connect(clientId, cookieA);
    // Grant times have a resolution of one second: the second grant must be newer.
    await new Promise((resolve) => setTimeout(resolve, 1100));
    const tokB = await connect(clientId, twoOrgCookieB);
    // Another user of org A holds a grant of the same client: it must survive.
    const bystander = await connect(clientId, world.A.cookies.admin);

    const [rowA, rowB] = [
      (await consentRows(userId, clientId)).find(
        (r) => r.reference_id === world.A.tenant.tenantId,
      ),
      (await consentRows(userId, clientId)).find(
        (r) => r.reference_id === world.B.tenant.tenantId,
      ),
    ];
    expect(rowB?.created_at.getTime() ?? 0).toBeGreaterThan(
      rowA?.created_at.getTime() ?? 0,
    );
    const apps = await list(cookieA);
    const mine = apps.filter((a) => a.clientName.startsWith("apps-"));
    expect(mine.map((a) => a.organizationId)).toEqual([
      world.B.tenant.tenantId,
      world.A.tenant.tenantId,
    ]);
    expect(mine.map((a) => a.id)).toEqual([rowB?.id, rowA?.id]);
    const last = (await refreshRows(userId, clientId)).filter(
      (r) => r.reference_id === world.A.tenant.tenantId,
    );
    const lastUsed = Date.parse(mine[1]?.lastUsedAt ?? "");
    expect(
      Math.abs(lastUsed - (last.at(-1)?.created_at.getTime() ?? 0)),
    ).toBeLessThanOrEqual(15 * 60_000);

    const beforeOther = await oauthDigestOf(world.A.userIds.admin, clientId);
    const beforeB = await tenantTables(world.B);
    const res = await revoke(cookieA, rowA?.id ?? "");
    expect(res.status, await res.clone().text()).toBe(200);
    expect(await res.json()).toEqual({ ok: true });

    // Side effects: this consent and its refresh tokens are gone; the other org, the other user and the client stay.
    expect(await consentRows(userId, clientId)).toHaveLength(1);
    expect(
      (await refreshRows(userId, clientId)).map((r) => r.reference_id),
    ).toEqual([world.B.tenant.tenantId]);
    expect(await oauthDigestOf(world.A.userIds.admin, clientId)).toBe(
      beforeOther,
    );
    expect(
      (await admin`select 1 from oauth_client where client_id = ${clientId}`)
        .length,
    ).toBe(1);
    expect(await tenantTables(world.B)).toEqual(beforeB);

    // Read back: the list, the old tokens, the refresh.
    expect(
      (await list(cookieA))
        .filter((a) => a.clientName.startsWith("apps-"))
        .map((a) => a.id),
    ).toEqual([rowB?.id]);
    expect((await mcp(tokA.access_token)).status).toBe(401);
    expect(
      (await refreshGrant(clientId, tokA.refresh_token ?? "")).status,
    ).toBe(400);
    expect((await mcp(tokB.access_token)).status).toBe(200);
    expect((await mcp(bystander.access_token)).status).toBe(200);
    expect(
      (await refreshGrant(clientId, tokB.refresh_token ?? "")).status,
    ).toBe(200);

    // A second revoke of the same id: the consent no longer exists.
    const gone = await revoke(cookieA, rowA?.id ?? "");
    expect(gone.status).toBe(404);
  });

  it.each(ORG_ROLES.map((role) => ({ role })))(
    "the $role of the org revokes their own grant",
    async ({ role }) => {
      const org = world.B;
      const cookie = org.cookies[role as OrgRole];
      await connect(clientId, cookie);
      const [row] = await consentRows(org.userIds[role], clientId);
      const res = await revoke(cookie, row?.id ?? "");
      expect(res.status).toBe(200);
      expect(await consentRows(org.userIds[role], clientId)).toHaveLength(0);
      expect(await refreshRows(org.userIds[role], clientId)).toHaveLength(0);
    },
  );

  it("answers 404 for another user's consent, another organization's consent and an unknown id, and changes nothing", async () => {
    await connect(clientId, world.A.cookies.member);
    const [foreign] = await consentRows(world.A.userIds.member, clientId);
    const beforeA = await tenantTables(world.A);
    const beforeB = await tenantTables(world.B);
    const digest = await oauthDigestOf(world.A.userIds.member, clientId);
    for (const [cookie, id] of [
      [world.A.cookies.viewer, foreign?.id ?? ""],
      [world.B.cookies.owner, foreign?.id ?? ""],
      [world.A.cookies.owner, `no-such-${randomUUID()}`],
    ] as const) {
      const res = await revoke(cookie, id);
      expect(res.status).toBe(404);
      expect(errorSchema.parse(await res.json()).code).toBe("NOT_FOUND");
    }
    expect(await oauthDigestOf(world.A.userIds.member, clientId)).toBe(digest);
    expect(await tenantTables(world.A)).toEqual(beforeA);
    expect(await tenantTables(world.B)).toEqual(beforeB);
  });

  const consentRoutes = [
    { method: "GET" as const, path: "/api/v1/account/oauth-consents" },
    {
      method: "POST" as const,
      path: "/api/v1/account/oauth-consents/x/revoke",
    },
  ];
  it.each(consentRoutes)(
    "$method $path with no credential and the exact Origin is 401 UNAUTHORIZED",
    async ({ method, path }) => {
      const res = await fetch(`${server.baseUrl}${path}`, {
        method,
        headers: { origin: server.baseUrl, "content-type": "application/json" },
        ...(method === "POST" ? { body: "{}" } : {}),
      });
      expect(res.status).toBe(401);
      expect(errorSchema.parse(await res.json()).code).toBe("UNAUTHORIZED");
    },
  );
  it.each(consentRoutes)(
    "$method $path with an invalid Bearer credential is 401",
    async ({ method, path }) => {
      const res = await api(
        server,
        { bearer: "not-a-credential" },
        method,
        path,
        method === "POST" ? {} : undefined,
      );
      expect(res.status).toBe(401);
    },
  );
  it("is session only: service keys and personal tokens get 401 on list and revoke", async () => {
    for (const { name, credential } of apiCredentials(world.A)) {
      if ("cookie" in credential) continue;
      for (const { method, path } of consentRoutes) {
        const res = await api(
          server,
          credential,
          method,
          path,
          method === "POST" ? {} : undefined,
        );
        expect(res.status, `${name} ${method} ${path}`).toBe(401);
      }
    }
  });
});

// ---- membership and sweep ------------------------------------------------------------------------

describe("grants and membership", () => {
  it("joining an organization again starts with no OAuth grant there: accepting an invitation wipes the old ones and leaves other organizations alone", async () => {
    const clientId = await registerClient(`join-${randomUUID()}`);
    const org = world.B;
    const tenantC = await seedTenant(admin, "oauth-join");
    // An owner, so the last-owner guard lets the members come and go.
    await seedSession(admin, tenantC);
    const email = `join-${randomUUID()}@example.test`;
    const inB = await seedSession(
      admin,
      org.tenant,
      undefined,
      "member",
      email,
    );
    const inC = await seedSession(admin, tenantC, undefined, "member", email);
    const [user] = await admin<
      { id: string }[]
    >`select id from "user" where email = ${email}`;
    const userId = user?.id ?? "";
    await connect(clientId, inB);
    await connect(clientId, inC);
    expect(await consentRows(userId, clientId)).toHaveLength(2);

    // Leaves B without the leave hook (a state the API cannot leave behind), then the owner of B invites the user back and the user accepts.
    await admin`delete from member where organization_id = ${org.tenant.tenantId} and user_id = ${userId}`;
    const invited = await sendJson(
      server,
      org.cookies.owner,
      "POST",
      "/api/v1/auth/organization/invite-member",
      { email, role: "member" },
    );
    expect(invited.status, await invited.clone().text()).toBe(200);
    const { id: invitationId } = z
      .object({ id: z.string() })
      .parse(await invited.json());
    const res = await sendJson(
      server,
      inC,
      "POST",
      "/api/v1/auth/organization/accept-invitation",
      { invitationId },
    );
    expect(res.status, await res.clone().text()).toBe(200);

    const remaining = await consentRows(userId, clientId);
    expect(remaining.map((r) => r.reference_id)).toEqual([tenantC.tenantId]);
    expect(
      (await refreshRows(userId, clientId)).map((r) => r.reference_id),
    ).toEqual([tenantC.tenantId]);
    const listed = connectedAppsSchema.parse(
      (
        await api(
          server,
          { cookie: inC },
          "GET",
          "/api/v1/account/oauth-consents",
        )
      ).body,
    );
    expect(
      listed
        .filter((a) => a.clientName.startsWith("join-"))
        .map((a) => a.organizationId),
    ).toEqual([tenantC.tenantId]);
  });
});

describe("auth:sweep", () => {
  it("deletes expired codes, refresh tokens expired over 7 days ago and idle self-registered clients, and keeps the rest", async () => {
    const live = await registerClient(`sweep-live-${randomUUID()}`);
    const idle = await registerClient(`sweep-idle-${randomUUID()}`);
    const userId = world.A.userIds.viewer;
    await connect(live, world.A.cookies.viewer);
    // Rows the API only produces after the wall clock moves: built by SQL.
    await admin`update oauth_client set created_at = now() - interval '100 days' where client_id in ${admin([live, idle])}`;
    const oldCode = `sweep-${randomUUID()}`;
    await admin`insert into verification (id, identifier, value, expires_at) values (${oldCode}, ${oldCode}, '{}', now() - interval '1 hour')`;
    const stale = randomUUID();
    const recent = randomUUID();
    for (const [id, ago] of [
      [stale, "8 days"],
      [recent, "1 day"],
    ] as const) {
      await admin`insert into oauth_refresh_token (id, token, client_id, user_id, reference_id, scopes, expires_at, created_at)
        values (${id}, ${`tok-${id}`}, ${live}, ${userId}, ${world.A.tenant.tenantId}, ${["mcp"]}, now() - ${ago}::interval, now() - interval '40 days')`;
    }

    await runTaskUntil(server, "auth:sweep", async () => {
      const [row] = await admin<
        { n: number }[]
      >`select count(*)::int as n from verification where id = ${oldCode}`;
      return row?.n === 0;
    });

    const exists = async (
      table: "oauth_client" | "oauth_refresh_token",
      col: string,
      value: string,
    ) =>
      (
        await admin`select 1 from ${admin(table)} where ${admin(col)} = ${value}`
      ).length;
    expect(await exists("oauth_refresh_token", "id", stale)).toBe(0);
    expect(await exists("oauth_refresh_token", "id", recent)).toBe(1);
    expect(await exists("oauth_client", "client_id", idle)).toBe(0);
    // A client with a recent consent stays, with its consent.
    expect(await exists("oauth_client", "client_id", live)).toBe(1);
    expect(await consentRows(userId, live)).toHaveLength(1);
  });
});

// A user of an organization with no OAuth state stays out of every table above.
describe("tokens of other organizations", () => {
  it("a token carries one organization: the same user's token for org A never reads org B", async () => {
    const clientId = await registerClient(`orgs-${randomUUID()}`);
    const tokA = await connect(clientId, twoOrgCookieA);
    const tokB = await connect(clientId, twoOrgCookieB);
    expect(await projectsOf(tokA.access_token)).toEqual([
      world.A.tenant.projectId,
    ]);
    expect(await projectsOf(tokB.access_token)).toEqual([
      world.B.tenant.projectId,
    ]);
    expect(decodeJwt(tokA.access_token).payload.org).toBe(
      world.A.tenant.tenantId,
    );
    expect(decodeJwt(tokB.access_token).payload.org).toBe(
      world.B.tenant.tenantId,
    );
  });
});

// ---- the MCP endpoint ----------------------------------------------------------------------------

describe("MCP endpoint with an OAuth access token", () => {
  it("answers a request with no token with 401 and the metadata of the resource", async () => {
    const res = await rpc(undefined, "tools/list");
    expect(res.status).toBe(401);
    expect(res.headers.get("www-authenticate") ?? "").toContain(
      `resource_metadata="${server.baseUrl}/.well-known/oauth-protected-resource/api/v1/mcp"`,
    );
    const metadata = await fetch(
      `${server.baseUrl}/.well-known/oauth-protected-resource/api/v1/mcp`,
    );
    expect(await metadata.json()).toEqual({
      resource: mcpResource(),
      authorization_servers: [`${server.baseUrl}/api/auth`],
      scopes_supported: ["mcp"],
      bearer_methods_supported: ["header"],
    });
    const as = z
      .record(z.string(), z.unknown())
      .parse(
        await (
          await fetch(
            `${server.baseUrl}/.well-known/oauth-authorization-server/api/auth`,
          )
        ).json(),
      );
    for (const key of [
      "introspection_endpoint",
      "userinfo_endpoint",
      "end_session_endpoint",
    ]) {
      expect(as, key).not.toHaveProperty(key);
    }
    expect(as.registration_endpoint).toBe(
      `${server.baseUrl}/api/auth/oauth2/register`,
    );
  });

  it("serves the well-known documents at the root with the same JSON as the suffixed ones", async () => {
    for (const [root, suffixed] of [
      ["oauth-protected-resource", "oauth-protected-resource/api/v1/mcp"],
      ["oauth-authorization-server", "oauth-authorization-server/api/auth"],
    ] as const) {
      const rootRes = await fetch(`${server.baseUrl}/.well-known/${root}`);
      expect(rootRes.status, root).toBe(200);
      expect(rootRes.headers.get("content-type"), root).toContain(
        "application/json",
      );
      expect(await rootRes.json(), root).toEqual(
        await (await fetch(`${server.baseUrl}/.well-known/${suffixed}`)).json(),
      );
    }
  });

  it("forbids framing the consent page", async () => {
    const res = await fetch(`${server.baseUrl}/oauth/consent`);
    expect(res.status).toBe(200);
    expect(res.headers.get("x-frame-options")).toBe("DENY");
    expect(res.headers.get("content-security-policy")).toBe(
      "frame-ancestors 'none'",
    );
  });

  it("serves the 29 tools of the server to a token, and the REST API refuses that token", async () => {
    const clientId = await registerClient(`mcp-tools-${randomUUID()}`);
    const tokens = await connect(clientId, world.A.cookies.member);
    expect(await toolNames(tokens.access_token)).toHaveLength(29);
    await expectRestRefuses(tokens.access_token);
    // The REST API is not an OAuth resource: no document, and the registered resource is the MCP server.
    const document = await fetch(
      `${server.baseUrl}/.well-known/oauth-protected-resource/api/v1`,
    );
    expect(document.status).toBe(404);
    const [resources] = await admin<
      { n: number }[]
    >`select count(*)::int as n from oauth_client_resource where client_id = ${clientId} and resource_id like ${`${server.baseUrl}%`}`;
    expect(resources?.n).toBe(1);
  });

  it("completes the flow of a client that sends no resource: the token is for the MCP server", async () => {
    const clientId = await registerClient(`mcp-noresource-${randomUUID()}`);
    const { verifier, challenge } = pkce();
    const location = await authorizeLocation(
      { clientId, challenge, resource: null },
      world.B.cookies.member,
    );
    const consent = await consentPost(world.B.cookies.member, {
      accept: true,
      oauth_query: location.search.slice(1),
    });
    const code =
      new URL(
        z.object({ url: z.string() }).parse(await consent.json()).url,
      ).searchParams.get("code") ?? "";
    const res = await tokenRequest({
      grant_type: "authorization_code",
      code,
      redirect_uri: REDIRECT,
      client_id: clientId,
      code_verifier: verifier,
    });
    expect(res.status, await res.clone().text()).toBe(200);
    const { access_token: token } = tokensSchema.parse(await res.json());
    expect(token.split(".")).toHaveLength(3);
    expect(decodeJwt(token).payload.aud).toBe(mcpResource());
    expect(await toolNames(token)).toHaveLength(29);
  });

  it("stops a token and its refresh token when the consent is revoked (test seam route)", async () => {
    const clientId = await registerClient(`mcp-seam-${randomUUID()}`);
    const tokens = await connect(clientId, world.B.cookies.viewer);
    expect(await toolNames(tokens.access_token)).toHaveLength(29);
    const [consent] = await consentRows(world.B.userIds.viewer, clientId);
    const revoked = await fetch(`${server.baseUrl}/api/_test/revoke-consent`, {
      method: "POST",
      headers: { "content-type": "application/json", origin: server.baseUrl },
      body: JSON.stringify({
        userId: world.B.userIds.viewer,
        consentId: consent?.id,
      }),
    });
    expect(revoked.status, await revoked.clone().text()).toBe(200);
    expect(await consentRows(world.B.userIds.viewer, clientId)).toHaveLength(0);
    expect(await refreshRows(world.B.userIds.viewer, clientId)).toHaveLength(0);
    expect((await rpc(tokens.access_token, "tools/list")).status).toBe(401);
    expect(
      (await refreshGrant(clientId, tokens.refresh_token ?? "")).status,
    ).toBe(400);
  });

  it("answers 403 once the user is no longer a member of the organization", async () => {
    const tenant = await seedTenant(admin, "oauth-removed");
    const email = `it-${randomUUID()}@example.test`;
    const cookie = await seedSession(
      admin,
      tenant,
      AUTH_SECRET,
      "owner",
      email,
    );
    // A second owner, so the last-owner guard lets the first member go.
    await seedSession(admin, tenant);
    const clientId = await registerClient(`mcp-removed-${randomUUID()}`);
    const { access_token: token } = await connect(clientId, cookie);
    expect(await toolNames(token)).toHaveLength(29);
    await admin`delete from member where organization_id = ${tenant.tenantId} and user_id = (select id from "user" where email = ${email})`;
    expect((await rpc(token, "tools/list")).status).toBe(403);
  });

  it("ends the grants of a user who leaves or is removed from the organization: 401 on the MCP endpoint, refresh refused, no grant left", async () => {
    const tenant = await seedTenant(admin, "oauth-left");
    const leaverEmail = `it-${randomUUID()}@example.test`;
    const removedEmail = `it-${randomUUID()}@example.test`;
    const leaver = await seedSession(
      admin,
      tenant,
      AUTH_SECRET,
      "owner",
      leaverEmail,
    );
    // A second owner, so the last-owner guard lets the first member leave; it also removes the third.
    const owner = await seedSession(admin, tenant);
    const removed = await seedSession(
      admin,
      tenant,
      AUTH_SECRET,
      "member",
      removedEmail,
    );
    const clientId = await registerClient(`mcp-left-${randomUUID()}`);
    const grantsOf = async (email: string): Promise<number> => {
      const [row] = await admin<
        { n: number }[]
      >`select count(*)::int as n from oauth_consent where reference_id = ${tenant.tenantId} and user_id = (select id from "user" where email = ${email})`;
      return row?.n ?? -1;
    };
    const leaverTokens = await connect(clientId, leaver);
    const removedTokens = await connect(clientId, removed);
    expect(await grantsOf(leaverEmail)).toBe(1);
    expect(await grantsOf(removedEmail)).toBe(1);

    const left = await sendJson(
      server,
      leaver,
      "POST",
      "/api/v1/auth/organization/leave",
      {
        organizationId: tenant.tenantId,
      },
    );
    expect(left.status, await left.clone().text()).toBe(200);
    const kicked = await sendJson(
      server,
      owner,
      "POST",
      "/api/v1/auth/organization/remove-member",
      {
        organizationId: tenant.tenantId,
        memberIdOrEmail: removedEmail,
      },
    );
    expect(kicked.status, await kicked.clone().text()).toBe(200);

    for (const [tokens, email] of [
      [leaverTokens, leaverEmail],
      [removedTokens, removedEmail],
    ] as const) {
      expect((await rpc(tokens.access_token, "tools/list")).status).toBe(401);
      expect(
        (await refreshGrant(clientId, tokens.refresh_token ?? "")).status,
      ).toBe(400);
      expect(await grantsOf(email)).toBe(0);
    }
  });

  it("refuses a token that was issued for another resource", async () => {
    const clientId = await registerClient(`mcp-audience-${randomUUID()}`);
    const other = "https://other.example.com/api";
    // A second protected resource: the server registers no other, so the row is seeded.
    await admin`insert into oauth_resource (id, identifier, name, created_at, updated_at) values (${randomUUID()}, ${other}, 'other', now(), now()) on conflict do nothing`;
    await admin`insert into oauth_client_resource (id, client_id, resource_id, created_at) values (${randomUUID()}, ${clientId}, ${other}, now())`;
    const { verifier, challenge } = pkce();
    const location = await authorizeLocation(
      { clientId, challenge, resource: other },
      world.B.cookies.admin,
    );
    const consent = await consentPost(world.B.cookies.admin, {
      accept: true,
      oauth_query: location.search.slice(1),
    });
    const code =
      new URL(
        z.object({ url: z.string() }).parse(await consent.json()).url,
      ).searchParams.get("code") ?? "";
    const res = await tokenRequest({
      grant_type: "authorization_code",
      code,
      redirect_uri: REDIRECT,
      client_id: clientId,
      code_verifier: verifier,
      resource: other,
    });
    expect(res.status, await res.clone().text()).toBe(200);
    const { access_token: token } = tokensSchema.parse(await res.json());
    // Valid and signed by this server, but not addressed to the MCP server.
    expect((await rpc(token, "tools/list")).status).toBe(401);
  });

  it("lets a client registered with the CLI complete the flow, and stops it when the CLI disables it", async () => {
    const cookie = world.B.cookies.member;
    const added = await oauthCli(
      "add",
      "--name",
      "Registered by hand",
      "--redirect-uri",
      "http://127.0.0.1/callback",
    );
    const clientId = /client_id\s+(\S+)/.exec(added)?.[1] ?? "";
    expect(clientId).not.toBe("");
    expect(await oauthCli("list")).toContain(
      `${clientId}\tcli\tactive\tRegistered by hand`,
    );
    // Loopback redirects match on any port (RFC 8252).
    const { access_token: token } = await connect(
      clientId,
      cookie,
      "http://127.0.0.1:51789/callback",
    );
    expect(await toolNames(token)).toHaveLength(29);

    await oauthCli("disable", clientId);
    const refused = await fetch(
      `${server.baseUrl}/api/auth/oauth2/authorize?${new URLSearchParams({
        response_type: "code",
        client_id: clientId,
        redirect_uri: REDIRECT,
      })}`,
      { headers: fresh({ cookie }), redirect: "manual" },
    );
    const refusal = refused.headers.get("location") ?? (await refused.text());
    expect(refusal).toMatch(/client_disabled/);
    // The token of a disabled client stops at once.
    expect((await rpc(token, "tools/list")).status).toBe(401);
  });

  it("answers 401, never 500, to a bearer that looks like a JWT and is not one", async () => {
    const b64 = (value: string): string =>
      Buffer.from(value).toString("base64url");
    const garbage = [
      "aaa.bbb.ccc",
      "eyJ.e30.x",
      `${b64("not json")}.${b64("{}")}.${b64("sig")}`,
      `${b64('{"alg":"none"}')}.${b64("{}")}.`,
      `${b64('{"alg":"HS256","typ":"at+jwt","kid":"x"}')}.${b64('{"sub":"u"}')}.${b64("sig")}`,
      `${b64('{"alg":"EdDSA","typ":"at+jwt"}')}.e30.${b64("sig")}`,
      "a.b.c.d",
      "....",
    ];
    for (const token of garbage) {
      expect((await rpc(token, "tools/list")).status, token).toBe(401);
      const rest = await fetch(`${server.baseUrl}/api/v1/projects`, {
        headers: { authorization: `Bearer ${token}` },
      });
      expect(rest.status, token).toBe(401);
    }
  });
});
