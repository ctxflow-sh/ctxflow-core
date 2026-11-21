/** Payload handed to the magic-link sender by the auth plugin. */
export interface MagicLinkMessage {
  email: string;
  url: string;
}

/**
 * Delivers a sign-in link. No mail provider yet: the link is logged to the
 * server console. Replace the body with a provider call when one is chosen.
 */
export function sendMagicLink({ email, url }: MagicLinkMessage): Promise<void> {
  console.info(`[auth] magic link for ${email}: ${url}`);
  return Promise.resolve();
}
