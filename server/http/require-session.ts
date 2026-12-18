import { unauthorized } from "../errors";
import { kickDue } from "../jobs/jobs.service";
import { useAuth } from "./auth";
import type { H3Event } from "h3";
import type { Auth } from "./auth";

export type AuthSession = NonNullable<
  Awaited<ReturnType<Auth["api"]["getSession"]>>
>;

/** Returns the session of the request, or throws `DomainError` UNAUTHORIZED. */
export async function requireSession(event: H3Event): Promise<AuthSession> {
  const session = await useAuth().api.getSession({ headers: event.headers });
  if (session === null) {
    throw unauthorized();
  }
  kickDue();
  return session;
}
