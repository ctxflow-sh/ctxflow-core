/**
 * Session guard. Every page needs a session except `/docs` (public guides) and `/login`, which sends a
 * signed-in user to `?next` (or `/`). A signed-in user without an active
 * organization is sent to `/onboarding` to create one. The session is loaded
 * once per SSR request and again on client navigations (not on the hydration
 * navigation).
 */
import { safeNext } from "@/lib/safe-next";

const PUBLIC_PATHS = new Set(["/login"]);
const NO_ORG_PATHS = ["/onboarding", "/accept-invitation/"];

export default defineNuxtRouteMiddleware(async (to) => {
  // The customer guides are public: they are linked before sign-up.
  if (to.path === "/docs" || to.path.startsWith("/docs/")) return undefined;
  const state = useSession();
  const session =
    import.meta.client && useNuxtApp().isHydrating && state.value !== undefined
      ? state.value
      : await loadSession();
  const signedIn = session !== null;

  if (PUBLIC_PATHS.has(to.path)) {
    return signedIn ? navigateTo(safeNext(to.query.next)) : undefined;
  }
  if (!signedIn) {
    return navigateTo({ path: "/login", query: { next: to.fullPath } });
  }
  const hasOrg = session.session.activeOrganizationId != null;
  const orgOptional = NO_ORG_PATHS.some((p) => to.path.startsWith(p));
  if (!hasOrg && !orgOptional) return navigateTo("/onboarding");
  return undefined;
});
