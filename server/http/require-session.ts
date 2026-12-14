import { createError } from "h3";
import { useAuth } from "../utils/auth";
import type { H3Event } from "h3";
import type { Auth } from "../auth";

export type AuthSession = NonNullable<
  Awaited<ReturnType<Auth["api"]["getSession"]>>
>;

/** Returns the session of the request, or throws 401. */
export async function requireSession(event: H3Event): Promise<AuthSession> {
  const session = await useAuth().api.getSession({ headers: event.headers });
  if (session === null) {
    throw createError({ statusCode: 401, statusMessage: "Unauthorized" });
  }
  return session;
}
