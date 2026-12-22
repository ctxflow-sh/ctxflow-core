import type { RouteLocationNormalized, RouteLocationRaw } from "vue-router";
import { showNotice } from "@/lib/notice";

/**
 * The link of the confirmation email lands on `?emailVerified=1&email=<address>`. Whatever page that is, and wherever
 * the session guard sends the user next (a signed-in user stays or goes on, a signed-out one to /login), the notice is
 * told once and the two parameters leave the address.
 */
export function emailConfirmedNotice(
  to: RouteLocationNormalized,
): RouteLocationRaw | undefined {
  if (to.query.emailVerified === undefined) return undefined;
  const email = to.query.email;
  showNotice({
    title: "Email confirmed",
    testid: "notice-email-confirmed",
    email: typeof email === "string" ? email : undefined,
  });
  const query = { ...to.query };
  delete query.emailVerified;
  delete query.email;
  return { path: to.path, query, hash: to.hash };
}

/** Whether the navigation that just ended replaced the history entry (vue-router marks it in the history state). */
export function wasReplace(): boolean {
  const state = history.state as { replaced?: boolean } | null;
  return state?.replaced === true;
}
