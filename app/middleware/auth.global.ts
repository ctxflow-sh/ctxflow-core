/**
 * Session guard. Every page needs a session except `/login`, which sends a
 * signed-in user to `/`.
 */
const PUBLIC_PATHS = new Set(["/login"]);

export default defineNuxtRouteMiddleware(async (to) => {
  const headers = useRequestHeaders(["cookie"]);
  const { data } = await useAuthClient().getSession({
    fetchOptions: { headers },
  });
  const signedIn = data !== null;

  if (PUBLIC_PATHS.has(to.path)) {
    return signedIn ? navigateTo("/") : undefined;
  }
  if (!signedIn) return navigateTo("/login");
  return undefined;
});
