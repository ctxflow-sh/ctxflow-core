import { stashActivationToken } from "@/lib/license-view";

/**
 * Email link `/license/activate#token=…`. A signed-out visitor is redirected to `/login`, and the
 * browser keeps the fragment on that entry. Before any redirect can lose it, the token moves to
 * browser storage (the sign-in may finish in another tab) and the fragment is removed from the address bar and the
 * history. The activation page takes it from there once. The fragment is never sent to the server.
 */
export default defineNuxtPlugin((nuxtApp) => {
  const { pathname, hash, search } = window.location;
  const onActivation = pathname === "/license/activate";
  const onLoginFromActivation =
    pathname === "/login" &&
    new URLSearchParams(search).get("next")?.startsWith("/license/activate") ===
      true;
  if (!onActivation && !onLoginFromActivation) return;
  const token = new URLSearchParams(hash.slice(1)).get("token");
  if (token === null) return;
  if (token.trim() !== "") stashActivationToken(token);
  // The router rewrites the address on its first navigation, so the fragment goes once it is ready.
  const clear = () =>
    history.replaceState(history.state, "", pathname + search);
  clear();
  nuxtApp.hook("app:mounted", clear);
});
