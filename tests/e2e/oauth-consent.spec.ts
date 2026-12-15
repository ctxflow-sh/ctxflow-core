import { createHash, randomBytes } from "node:crypto";
import { expect, test } from "./fixtures.ts";

const LOOPBACK = "http://127.0.0.1:8123";
const REDIRECT_URI = `${LOOPBACK}/callback`;

/** Registers a public client the way an app does (RFC 7591) and returns its `client_id`. */
async function registerClient(baseUrl: string): Promise<string> {
  const res = await fetch(`${baseUrl}/api/auth/oauth2/register`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({
      client_name: "E2E Connector",
      redirect_uris: [REDIRECT_URI],
      token_endpoint_auth_method: "none",
      grant_types: ["authorization_code", "refresh_token"],
      response_types: ["code"],
      scope: "mcp offline_access",
    }),
  });
  expect(res.status, await res.clone().text()).toBe(201);
  return ((await res.json()) as { client_id: string }).client_id;
}

/** The authorization request of a public client with PKCE, as the app opens it in the browser. */
function authorizeUrl(baseUrl: string, clientId: string): string {
  const challenge = createHash("sha256")
    .update(randomBytes(32).toString("base64url"))
    .digest("base64url");
  const query = new URLSearchParams({
    response_type: "code",
    client_id: clientId,
    redirect_uri: REDIRECT_URI,
    scope: "mcp offline_access",
    state: "e2e-state",
    code_challenge: challenge,
    code_challenge_method: "S256",
    resource: `${baseUrl}/api/v1/mcp`,
  });
  return `${baseUrl}/api/auth/oauth2/authorize?${query}`;
}

test("a user approves an unverified app, sees it in Connected apps and revokes it", async ({
  page,
  context,
  seed,
  admin,
  baseURL,
}) => {
  const base = baseURL ?? "";
  const tenant = await seed.emptyTenant("oauth-consent");
  await seed.signIn(context, tenant);
  const clientId = await registerClient(base);

  // Nothing listens on the loopback address: the navigation is answered here.
  const callbacks: string[] = [];
  await page.route(`${LOOPBACK}/**`, async (route) => {
    callbacks.push(route.request().url());
    await route.fulfill({ status: 200, body: "connected" });
  });

  await page.goto(authorizeUrl(base, clientId));
  await expect(page.getByTestId("oauth-consent-page")).toBeVisible();
  await expect(page.getByTestId("oauth-client-name")).toHaveText(
    "E2E Connector",
  );
  await expect(page.getByTestId("oauth-client-badge")).toHaveText(
    "Unverified app",
  );
  await expect(page.getByTestId("oauth-redirect-host")).toHaveText(
    REDIRECT_URI,
  );
  await expect(page.getByTestId("oauth-role")).toHaveText("owner");

  await page.getByTestId("oauth-approve").click();
  await page.waitForURL(`${LOOPBACK}/callback?**`);
  const redirected = new URL(callbacks[0] ?? "");
  expect(redirected.searchParams.get("code")).toBeTruthy();
  expect(redirected.searchParams.get("state")).toBe("e2e-state");

  const [consent] = await admin<
    { id: string }[]
  >`select id from oauth_consent where client_id = ${clientId} and reference_id = ${tenant.tenantId}`;
  const consentId = consent?.id ?? "";
  expect(consentId).not.toBe("");

  await page.goto("/credentials");
  const row = page.getByTestId(`oauth-app-row-${consentId}`);
  await expect(row).toBeVisible();
  await expect(page.getByTestId(`oauth-app-name-${consentId}`)).toHaveText(
    "E2E Connector",
  );
  await expect(page.getByTestId(`oauth-app-state-${consentId}`)).toHaveText(
    "never used",
  );
  await page.getByTestId(`oauth-app-revoke-${consentId}`).click();
  await page.getByTestId("oauth-app-revoke-confirm").click();
  await expect(row).toHaveCount(0);
  await expect(page.getByTestId("oauth-apps-empty")).toBeVisible();
  const left = await admin`select 1 from oauth_consent where id = ${consentId}`;
  expect(left).toHaveLength(0);
});

/**
 * Where each prompt settles. `login%09` is sent to the app home. `login` may end on the consent
 * page: the seeded session is renewed on each request, which runs the sign-in hook of the plugin and
 * strips the prompt (upstream behaviour). Both are fine; what matters is that there is no loop.
 */
for (const prompt of ["login", "login%09"]) {
  test(`a signed-in user whose app asks for prompt=${prompt} is sent to /login at most once`, async ({
    page,
    context,
    seed,
    baseURL,
  }) => {
    const base = baseURL ?? "";
    const tenant = await seed.emptyTenant("oauth-login-loop");
    await seed.signIn(context, tenant);
    const clientId = await registerClient(base);
    const logins: string[] = [];
    // Document requests, not `framenavigated`: the router also reports the page it just loaded.
    page.on("request", (request) => {
      if (
        request.isNavigationRequest() &&
        new URL(request.url()).pathname === "/login"
      ) {
        logins.push(request.url());
      }
    });

    // The raw suffix keeps `%09` encoded, as an app would send it.
    await page.goto(`${authorizeUrl(base, clientId)}&prompt=${prompt}`);
    await expect(page).not.toHaveURL(/\/login/);
    // Settled: nothing navigates again.
    await page.waitForLoadState("networkidle");
    await page.waitForTimeout(1500);
    expect([
      "/oauth/consent",
      `/projects/${tenant.projectId}/environments/${tenant.environmentId}`,
    ]).toContain(new URL(page.url()).pathname);
    expect(logins.length).toBeLessThanOrEqual(1);
  });
}
