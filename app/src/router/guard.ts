import type { RouteLocationNormalized, RouteLocationRaw } from "vue-router";
import { loadSession } from "@/composables/useSession";
import { oauthResumePath } from "@/lib/oauth-consent";
import { safeNext } from "@/lib/safe-next";

const PUBLIC_PATHS = new Set(["/login"]);
const NO_ORG_PATHS = ["/onboarding", "/accept-invitation/", "/oauth/consent"];

/**
 * Session guard. Every page needs a session except `/login`, which sends a signed-in user to
 * `?next` (or `/`). A signed-in user without an active organization is sent to `/onboarding` to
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
    const resume = oauthResumePath(to.fullPath.split("?")[1] ?? "");
    if (resume !== undefined) {
      location.assign(resume);
      return false;
    }
    return safeNext(to.query.next);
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
