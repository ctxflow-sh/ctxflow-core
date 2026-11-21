/**
 * Session guard. Every page needs a session except `/login`, which sends a
 * signed-in user to `/`. The session is loaded once per SSR request and again
 * on client navigations (not on the hydration navigation).
 */
const PUBLIC_PATHS = new Set(["/login"]);

export default defineNuxtRouteMiddleware(async (to) => {
  const state = useSession();
  const session =
    import.meta.client && useNuxtApp().isHydrating && state.value !== undefined
      ? state.value
      : await loadSession();
  const signedIn = session !== null;

  if (PUBLIC_PATHS.has(to.path)) {
    return signedIn ? navigateTo("/") : undefined;
  }
  if (!signedIn) return navigateTo("/login");
  return undefined;
});
