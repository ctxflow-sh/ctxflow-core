import type { RouteLocationNormalized, RouteLocationRaw } from "vue-router";
import { notice } from "@/lib/notice";

/**
 * The link of the confirmation email lands on `?emailVerified=1`. Whatever page that is, and wherever the session guard
 * sends the user next, the notice is told once and the parameter leaves the address.
 */
export function emailConfirmedNotice(
  to: RouteLocationNormalized,
): RouteLocationRaw | undefined {
  if (to.query.emailVerified === undefined) return undefined;
  notice("Email confirmed.", "notice-email-confirmed");
  const query = { ...to.query };
  delete query.emailVerified;
  return { path: to.path, query, hash: to.hash };
}
