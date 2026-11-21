/** Payload handed to the invitation sender by the organization plugin. */
export interface InvitationMessage {
  id: string;
  email: string;
  role: string;
  organizationName: string;
  /** Absolute URL of the accept-invitation page. */
  url: string;
}

/**
 * Delivers an invitation link. Same policy as `sendMagicLink`: logged outside
 * production, refused in production until a mail provider is configured.
 */
export function sendInvitation(message: InvitationMessage): Promise<void> {
  if (process.env.NODE_ENV === "production") {
    return Promise.reject(new Error("no mail provider configured"));
  }
  console.info(
    `[auth] invitation to ${message.email} for ${message.organizationName} as ${message.role}: ${message.url}`,
  );
  return Promise.resolve();
}
