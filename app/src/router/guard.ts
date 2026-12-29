import type { RouteLocationNormalized, RouteLocationRaw } from "vue-router";
import { loadSession } from "@/composables/useSession";
import { takeOAuthResume } from "@/lib/oauth-consent";
import { authProvidersQueryOptions, queryClient } from "@/lib/query-client";
import { safeNext } from "@/lib/safe-next";

const PUBLIC_PATHS = new Set(["/login", "/register", "/setup"]);
/** Pages for anyone, signed in or not: a reset link opens its page whoever is on the browser. */
const OPEN_PATHS = new Set(["/forgot-password", "/reset-password"]);
/** Pages that work with or without a session: the invitation page decides from what it finds. */
const OPEN_PREFIXES = ["/accept-invitation/"];
const NO_ORG_PATHS = ["/onboarding", "/accept-invitation/", "/oauth/consent"];
/** The pages of the user alone, matched whole: they work without an organization. */
const ACCOUNT_PATHS = new Set(["/account", "/notifications"]);

/**
 * Where the public sign-in pages send a visitor: `/login` and `/register` to `/setup` while the instance waits for
 * its first administrator, `/setup` to `/login` otherwise. Without an answer (the request failed)
 * the page stays, and shows its own load failure.
 */
async function setupRedirect(
  path: string,
): Promise<RouteLocationRaw | undefined> {
  if (path !== "/login" && path !== "/register" && path !== "/setup") {
    return undefined;
  }
  try {
    const { setupOpen } = await queryClient.query(authProvidersQueryOptions());
    if (path !== "/setup" && setupOpen) return "/setup";
    if (path === "/setup" && !setupOpen) return "/login";
  } catch {
    // No answer: stay on the page.
  }
  return undefined;
}

/**
 * Session guard. Every page needs a session except `/login` and `/register`, which send a signed-in user to
 * `?next` (or `/`). While the instance waits for its first administrator (`setupOpen`) `/login` is
 * `/setup`, and `/setup` is `/login` once it does not. `/accept-invitation/:id` serves a visitor with
 * or without a session. A signed-in user without an active organization is sent to `/onboarding` to
 * create one, except on `/account` and `/notifications`. The session is loaded again on every navigation.
 */
export async function authGuard(
  to: RouteLocationNormalized,
): Promise<RouteLocationRaw | boolean | undefined> {
  const session = await loadSession();
  const signedIn = session !== null;

  if (OPEN_PATHS.has(to.path)) return undefined;
  if (PUBLIC_PATHS.has(to.path)) {
    if (!signedIn) return setupRedirect(to.path);
    // An app sent the user to sign in again (prompt=login, select_account, max_age): resume its request.
    const resume = takeOAuthResume(to.fullPath.split("?")[1] ?? "");
    if (resume !== undefined) {
      location.assign(resume);
      return false;
    }
    return safeNext(to.query.next);
  }
  if (!signedIn && OPEN_PREFIXES.some((p) => to.path.startsWith(p))) {
    return undefined;
  }
  if (!signedIn) {
    // Never the fragment: it can hold a secret (the license activation token) and must not reach the server.
    return { path: "/login", query: { next: to.fullPath.split("#")[0] } };
  }
  const hasOrg = session.session.activeOrganizationId != null;
  // A deleted organization can be restored before the user has any active one.
  const orgOptional =
    ACCOUNT_PATHS.has(to.path) ||
    NO_ORG_PATHS.some((p) => to.path.startsWith(p)) ||
    to.path.startsWith("/pending-organization/");
  if (!hasOrg && !orgOptional) return "/onboarding";
  return undefined;
}
