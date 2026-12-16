import type { RouteLocationNormalized, RouteLocationRaw } from "vue-router";
import { loadSession } from "@/composables/useSession";
import { takeOAuthResume } from "@/lib/oauth-consent";
import { safeNext } from "@/lib/safe-next";

const PUBLIC_PATHS = new Set(["/login"]);
/** Pages that work with or without a session: the invitation page decides from what it finds. */
const OPEN_PREFIXES = ["/accept-invitation/"];
const NO_ORG_PATHS = ["/onboarding", "/accept-invitation/", "/oauth/consent"];

/**
 * Session guard. Every page needs a session except `/login`, which sends a signed-in user to
 * `?next` (or `/`), and `/accept-invitation/:id`, which serves a visitor with or without one. A signed-in user without an active organization is sent to `/onboarding` to
 * create one. The session is loaded again on every navigation.
 */
export async function authGuard(
  to: RouteLocationNormalized,
): Promise<RouteLocationRaw | boolean | undefined> {
  const session = await loadSession();
  const signedIn = session !== null;

  if (PUBLIC_PATHS.has(to.path)) {
    if (!signedIn) return undefined;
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
    NO_ORG_PATHS.some((p) => to.path.startsWith(p)) ||
    to.path.startsWith("/pending-organization/");
  if (!hasOrg && !orgOptional) return "/onboarding";
  return undefined;
}
