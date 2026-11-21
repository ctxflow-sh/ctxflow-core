/** Payload handed to the magic-link sender by the auth plugin. */
export interface MagicLinkMessage {
  email: string;
  url: string;
}

/**
 * Delivers a sign-in link. No mail provider yet: outside production the link
 * is logged to the server console; in production sending fails, because a
 * logged link would be a valid login for anyone with log access.
 * Replace the body with a provider call when one is chosen.
 */
export function sendMagicLink({ email, url }: MagicLinkMessage): Promise<void> {
  if (process.env.NODE_ENV === "production") {
    return Promise.reject(new Error("no mail provider configured"));
  }
  console.info(`[auth] magic link for ${email}: ${url}`);
  return Promise.resolve();
}
