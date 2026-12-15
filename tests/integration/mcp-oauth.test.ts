import { execFile } from "node:child_process";
import { createHash, randomBytes, randomUUID } from "node:crypto";
import { promisify } from "node:util";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { sendJson, startServer, type RunningServer } from "./harness.ts";
import { AUTH_SECRET, seedSession, seedTenant, type Tenant } from "./seed.ts";

const run = promisify(execFile);

let admin: postgres.Sql;
let server: RunningServer;
/** One dynamically registered client for the file: the registration endpoint is rate limited per address. */
let sharedClientId: string;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
  sharedClientId = await registerClient();
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

const REDIRECT = "http://127.0.0.1:8123/callback";

/** The two protected resources of the server under test. */
const mcpResource = (): string => `${server.baseUrl}/api/v1/mcp`;

/** A tenant whose owner is signed in. */
async function tenantWithOwner(
  label: string,
): Promise<{ tenant: Tenant; cookie: string }> {
  const tenant = await seedTenant(admin, label);
  return { tenant, cookie: await seedSession(admin, tenant) };
}

/** Registers a public client dynamically (RFC 7591), as a client does: no session, no cookie. */
function register(body: Record<string, unknown>): Promise<Response> {
  return fetch(`${server.baseUrl}/api/auth/oauth2/register`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(body),
  });
}

async function registerClient(redirectUri = REDIRECT): Promise<string> {
  const res = await register({
    client_name: "Test MCP client",
    redirect_uris: [redirectUri],
    token_endpoint_auth_method: "none",
    grant_types: ["authorization_code", "refresh_token"],
    response_types: ["code"],
    scope: "mcp offline_access",
  });
  expect(res.status, await res.clone().text()).toBe(201);
  return ((await res.json()) as { client_id: string }).client_id;
}

interface Tokens {
  access_token: string;
  refresh_token?: string;
  expires_in: number;
}

interface Options {
  /** The `resource` parameters of the authorization request (default: the MCP resource; empty: none sent). */
  resources?: string[];
  redirectUri?: string;
}

/**
 * The authorization code flow with PKCE of a native client, as the signed-in user of `cookie`:
 * authorize (a redirect to the consent page), the approval the page sends, and the token request.
 */
async function authorize(
  clientId: string,
  cookie: string,
  options: Options = {},
): Promise<Tokens> {
  const redirectUri = options.redirectUri ?? REDIRECT;
  const resources = options.resources ?? [mcpResource()];
  const verifier = randomBytes(32).toString("base64url");
  const challenge = createHash("sha256").update(verifier).digest("base64url");
  const query = new URLSearchParams({
    response_type: "code",
    client_id: clientId,
    redirect_uri: redirectUri,
    scope: "mcp offline_access",
    state: "s-1",
    code_challenge: challenge,
    code_challenge_method: "S256",
  });
  for (const resource of resources) query.append("resource", resource);
  const start = await fetch(
    `${server.baseUrl}/api/auth/oauth2/authorize?${query}`,
    {
      headers: { cookie },
      redirect: "manual",
    },
  );
  // A browser gets a 302; a fetch without `Sec-Fetch-Mode: navigate` gets the same address as JSON.
  const location =
    start.status === 302
      ? (start.headers.get("location") ?? "")
      : ((await start.json()) as { url: string }).url;
  const consentUrl = new URL(location, server.baseUrl);
  expect(consentUrl.pathname).toBe("/oauth/consent");

  const consent = await fetch(`${server.baseUrl}/api/auth/oauth2/consent`, {
    method: "POST",
    headers: {
      cookie,
      origin: server.baseUrl,
      "content-type": "application/json",
    },
    body: JSON.stringify({
      accept: true,
      oauth_query: consentUrl.search.slice(1),
    }),
  });
  expect(consent.status, await consent.clone().text()).toBe(200);
  const { url } = (await consent.json()) as { url: string };
  const redirected = new URL(url);
  expect(`${redirected.origin}${redirected.pathname}`).toBe(redirectUri);
  expect(redirected.searchParams.get("state")).toBe("s-1");
  const code = redirected.searchParams.get("code") ?? "";

  const form = new URLSearchParams({
    grant_type: "authorization_code",
    code,
    redirect_uri: redirectUri,
    client_id: clientId,
    code_verifier: verifier,
  });
  for (const resource of resources) form.append("resource", resource);
  const token = await fetch(`${server.baseUrl}/api/auth/oauth2/token`, {
    method: "POST",
    headers: { "content-type": "application/x-www-form-urlencoded" },
    body: form,
  });
  expect(token.status, await token.clone().text()).toBe(200);
  return (await token.json()) as Tokens;
}

/** One JSON-RPC call to `/api/v1/mcp` with an OAuth access token. */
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
  const body = (await res.json()) as { result: { tools: { name: string }[] } };
  return body.result.tools.map((t) => t.name);
}

/** A refresh token grant, as a public client sends it. */
function refresh(clientId: string, refreshToken: string): Promise<Response> {
  return fetch(`${server.baseUrl}/api/auth/oauth2/token`, {
    method: "POST",
    headers: { "content-type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({
      grant_type: "refresh_token",
      refresh_token: refreshToken,
      client_id: clientId,
    }),
  });
}

/** The REST API answers 401 `invalid_token` to an OAuth token, and does not point to OAuth. */
async function expectRestRefuses(token: string): Promise<void> {
  const res = await restProjects(token);
  expect(res.status).toBe(401);
  expect(res.headers.get("www-authenticate")).toBe(
    'Bearer error="invalid_token"',
  );
}

function restProjects(token: string): Promise<Response> {
  return fetch(`${server.baseUrl}/api/v1/projects`, {
    headers: { authorization: `Bearer ${token}` },
  });
}

describe("OAuth for the MCP server", () => {
  it("answers a request with no token with 401 and the metadata of the resource", async () => {
    const res = await rpc(undefined, "tools/list");
    expect(res.status).toBe(401);
    const challenge = res.headers.get("www-authenticate") ?? "";
    expect(challenge).toContain(
      `resource_metadata="${server.baseUrl}/.well-known/oauth-protected-resource/api/v1/mcp"`,
    );
    const metadata = await fetch(
      `${server.baseUrl}/.well-known/oauth-protected-resource/api/v1/mcp`,
    );
    expect(metadata.status).toBe(200);
    expect(await metadata.json()).toEqual({
      resource: mcpResource(),
      authorization_servers: [`${server.baseUrl}/api/auth`],
      scopes_supported: ["mcp"],
      bearer_methods_supported: ["header"],
    });
    const as = await fetch(
      `${server.baseUrl}/.well-known/oauth-authorization-server/api/auth`,
    );
    expect(as.status).toBe(200);
    const doc = (await as.json()) as Record<string, unknown>;
    expect(doc.issuer).toBe(`${server.baseUrl}/api/auth`);
    expect(doc.code_challenge_methods_supported).toEqual(["S256"]);
    // The endpoints this server closes are not advertised.
    for (const key of [
      "introspection_endpoint",
      "userinfo_endpoint",
      "end_session_endpoint",
    ]) {
      expect(doc, key).not.toHaveProperty(key);
    }
    expect(doc.registration_endpoint).toBe(
      `${server.baseUrl}/api/auth/oauth2/register`,
    );
  });

  it("forbids framing the consent page", async () => {
    const res = await fetch(`${server.baseUrl}/oauth/consent`);
    expect(res.status).toBe(200);
    expect(res.headers.get("x-frame-options")).toBe("DENY");
    expect(res.headers.get("content-security-policy")).toBe(
      "frame-ancestors 'none'",
    );
  });

  it("serves the well-known documents at the root too, with the same JSON as the suffixed ones", async () => {
    const get = async (path: string): Promise<Response> =>
      fetch(`${server.baseUrl}/.well-known/${path}`);
    for (const [root, suffixed] of [
      ["oauth-protected-resource", "oauth-protected-resource/api/v1/mcp"],
      ["oauth-authorization-server", "oauth-authorization-server/api/auth"],
    ] as const) {
      const rootRes = await get(root);
      expect(rootRes.status, root).toBe(200);
      expect(rootRes.headers.get("content-type"), root).toContain(
        "application/json",
      );
      expect(await rootRes.json(), root).toEqual(
        await (await get(suffixed)).json(),
      );
    }
  });

  it("completes the authorization code flow of a dynamically registered client", async () => {
    const { cookie } = await tenantWithOwner("oauth-flow");
    const clientId = sharedClientId;
    const tokens = await authorize(clientId, cookie);
    expect(tokens.expires_in).toBe(900);
    expect(tokens.refresh_token).toBeTruthy();

    // The connected apps list shows the app as in use once it holds a refresh token.
    const listed = await fetch(
      `${server.baseUrl}/api/v1/account/oauth-consents`,
      {
        headers: { cookie },
      },
    );
    expect(listed.status, await listed.clone().text()).toBe(200);
    const apps = (await listed.json()) as {
      clientName: string;
      lastUsedAt: string | null;
    }[];
    expect(apps).toHaveLength(1);
    expect(apps[0]?.lastUsedAt).not.toBeNull();

    expect(await toolNames(tokens.access_token)).toHaveLength(29);
    await expectRestRefuses(tokens.access_token);

    // A refresh gives a token that works too.
    const refreshed = await fetch(`${server.baseUrl}/api/auth/oauth2/token`, {
      method: "POST",
      headers: { "content-type": "application/x-www-form-urlencoded" },
      body: new URLSearchParams({
        grant_type: "refresh_token",
        refresh_token: tokens.refresh_token ?? "",
        client_id: clientId,
      }),
    });
    expect(refreshed.status, await refreshed.clone().text()).toBe(200);
    const next = (await refreshed.json()) as Tokens;
    expect(await toolNames(next.access_token)).toHaveLength(29);
  });

  it("refuses a dynamic registration whose redirect is not loopback or on an allowed host", async () => {
    for (const redirect of [
      "https://evil.example.com/callback",
      "myapp://callback",
    ]) {
      const res = await register({
        client_name: "Bad",
        redirect_uris: [redirect],
        token_endpoint_auth_method: "none",
        grant_types: ["authorization_code"],
        response_types: ["code"],
      });
      expect(res.status, redirect).toBe(400);
      expect(((await res.json()) as { error: string }).error).toBe(
        "invalid_redirect_uri",
      );
    }
    // Text fields are capped (the registration endpoint is rate limited, so one case).
    const long = await register({
      client_name: "x".repeat(201),
      redirect_uris: [REDIRECT],
      token_endpoint_auth_method: "none",
    });
    expect(long.status).toBe(400);
    // A client with a secret does not register itself either.
    const confidential = await register({
      client_name: "Secret",
      redirect_uris: [REDIRECT],
      token_endpoint_auth_method: "client_secret_basic",
    });
    expect(confidential.status).toBe(400);
  });

  it("stops serving a token and its refresh token when the consent is revoked", async () => {
    const { tenant, cookie } = await tenantWithOwner("oauth-revoked");
    const clientId = sharedClientId;
    const tokens = await authorize(clientId, cookie);
    expect(await toolNames(tokens.access_token)).toHaveLength(29);

    const [consent] = await admin<
      { id: string; user_id: string }[]
    >`select id, user_id from oauth_consent where client_id = ${clientId} and reference_id = ${tenant.tenantId}`;
    const revoked = await fetch(`${server.baseUrl}/api/_test/revoke-consent`, {
      method: "POST",
      headers: { "content-type": "application/json", origin: server.baseUrl },
      body: JSON.stringify({
        userId: consent?.user_id,
        consentId: consent?.id,
      }),
    });
    expect(revoked.status, await revoked.clone().text()).toBe(200);

    expect((await rpc(tokens.access_token, "tools/list")).status).toBe(401);
    const refreshed = await refresh(clientId, tokens.refresh_token ?? "");
    expect(refreshed.status).toBe(400);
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
    const clientId = sharedClientId;
    const { access_token: token } = await authorize(clientId, cookie);
    expect(await toolNames(token)).toHaveLength(29);

    await admin`delete from member where organization_id = ${tenant.tenantId} and user_id = (select id from "user" where email = ${email})`;
    expect((await rpc(token, "tools/list")).status).toBe(403);
  });

  it("ends the OAuth grants of a user who leaves or is removed from the organization: 401 on the MCP endpoint, refresh refused", async () => {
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
    const clientId = sharedClientId;
    const grantsOf = async (email: string) => {
      const [row] = await admin<
        { n: number }[]
      >`select count(*)::int as n from oauth_consent where reference_id = ${tenant.tenantId} and user_id = (select id from "user" where email = ${email})`;
      return row?.n;
    };

    const leaverTokens = await authorize(clientId, leaver);
    const removedTokens = await authorize(clientId, removed);
    expect(await toolNames(leaverTokens.access_token)).toHaveLength(29);
    expect(await toolNames(removedTokens.access_token)).toHaveLength(29);

    const left = await sendJson(
      server,
      leaver,
      "POST",
      "/api/auth/organization/leave",
      { organizationId: tenant.tenantId },
    );
    expect(left.status, await left.clone().text()).toBe(200);
    const kicked = await sendJson(
      server,
      owner,
      "POST",
      "/api/auth/organization/remove-member",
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
      const refreshed = await refresh(clientId, tokens.refresh_token ?? "");
      expect(refreshed.status).toBe(400);
      expect(await grantsOf(email)).toBe(0);
    }
  });

  it("refuses a token that was issued for another resource", async () => {
    const { cookie } = await tenantWithOwner("oauth-audience");
    const clientId = sharedClientId;
    const other = "https://other.example.com/api";
    await admin`insert into oauth_resource (id, identifier, name, created_at, updated_at) values (${randomUUID()}, ${other}, 'other', now(), now()) on conflict do nothing`;
    await admin`insert into oauth_client_resource (id, client_id, resource_id, created_at) values (${randomUUID()}, ${clientId}, ${other}, now())`;
    const { access_token: token } = await authorize(clientId, cookie, {
      resources: [other],
    });
    // Valid and signed by this server, but not addressed to the MCP server.
    expect((await rpc(token, "tools/list")).status).toBe(401);
  });

  it("lets a client registered with the CLI complete the flow", async () => {
    const { cookie } = await tenantWithOwner("oauth-cli");
    const env = {
      ...process.env,
      CTXFLOW_DATABASE_URL: inject("appUrl"),
      BETTER_AUTH_URL: server.baseUrl,
    };
    const added = await run(
      "pnpm",
      [
        "-s",
        "oauth:client",
        "add",
        "--name",
        "Registered by hand",
        "--redirect-uri",
        "http://127.0.0.1/callback",
      ],
      { env },
    );
    const clientId = /client_id\s+(\S+)/.exec(added.stdout)?.[1] ?? "";
    expect(clientId).not.toBe("");

    const listed = await run("pnpm", ["-s", "oauth:client", "list"], { env });
    expect(listed.stdout).toContain(
      `${clientId}\tcli\tactive\tRegistered by hand`,
    );

    // Loopback redirects match on any port (RFC 8252).
    const { access_token: token } = await authorize(clientId, cookie, {
      redirectUri: "http://127.0.0.1:51789/callback",
    });
    expect(await toolNames(token)).toHaveLength(29);

    await run("pnpm", ["-s", "oauth:client", "disable", clientId], { env });
    const refused = await fetch(
      `${server.baseUrl}/api/auth/oauth2/authorize?${new URLSearchParams({
        response_type: "code",
        client_id: clientId,
        redirect_uri: REDIRECT,
      })}`,
      { headers: { cookie }, redirect: "manual" },
    );
    const refusal = refused.headers.get("location") ?? (await refused.text());
    expect(refusal).toMatch(/disabled|invalid_client/);
    // The token of a disabled client stops at once.
    expect((await rpc(token, "tools/list")).status).toBe(401);
  });

  it("lets a client that publishes its own metadata document complete the flow", async () => {
    const { cookie } = await tenantWithOwner("oauth-cimd");
    const clientId = `https://cimd.example.com/${randomUUID()}.json`;
    const document = await fetch(`${server.baseUrl}/api/_test/cimd-document`, {
      method: "POST",
      headers: { "content-type": "application/json", origin: server.baseUrl },
      body: JSON.stringify({
        clientId,
        document: {
          client_id: clientId,
          client_name: "CIMD client",
          redirect_uris: [REDIRECT],
          token_endpoint_auth_method: "none",
          grant_types: ["authorization_code", "refresh_token"],
          response_types: ["code"],
        },
      }),
    });
    expect(document.status).toBe(200);

    const { access_token: token } = await authorize(clientId, cookie);
    expect(await toolNames(token)).toHaveLength(29);
    const [row] = await admin<
      { client_discovery_id: string | null }[]
    >`select client_discovery_id from oauth_client where client_id = ${clientId}`;
    expect(row?.client_discovery_id).toBeTruthy();
  });

  it("completes the flow of a client that sends no resource: the token is for the MCP server", async () => {
    const { cookie } = await tenantWithOwner("oauth-noresource");
    const { access_token: token } = await authorize(sharedClientId, cookie, {
      resources: [],
    });
    expect(token.split(".")).toHaveLength(3);
    expect(await toolNames(token)).toHaveLength(29);
  });

  it("refuses an OAuth token on the REST API, which takes keys only", async () => {
    const { cookie } = await tenantWithOwner("oauth-rest");
    const { access_token: token } = await authorize(sharedClientId, cookie);
    expect(await toolNames(token)).toHaveLength(29);
    await expectRestRefuses(token);
    // The REST API is not an OAuth resource: no document, and the registered resource is the MCP server.
    const document = await fetch(
      `${server.baseUrl}/.well-known/oauth-protected-resource/api/v1`,
    );
    expect(document.status).toBe(404);
    const [resources] = await admin<
      { n: number }[]
    >`select count(*)::int as n from oauth_client_resource where client_id = ${sharedClientId} and resource_id like ${`${server.baseUrl}%`}`;
    expect(resources?.n).toBe(1);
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
      const mcp = await rpc(token, "tools/list");
      expect(mcp.status, token).toBe(401);
      expect((await restProjects(token)).status, token).toBe(401);
    }
  });
});
