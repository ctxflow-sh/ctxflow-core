import { sendMail } from "../mail";
import { log } from "../log";
import { MailDeliveryError } from "./mail-delivery-error";

/** Payload handed to the invitation sender by the organization plugin. */
export interface InvitationMessage {
  id: string;
  email: string;
  role: string;
  organizationName: string;
  /** Absolute URL of the accept-invitation page. */
  url: string;
}

/** Sends an invitation link; a delivery failure is logged and answered with a generic error. */
export async function sendInvitation(
  message: InvitationMessage,
): Promise<void> {
  try {
    const org = `"${message.organizationName.replace(/\s+/g, " ").trim()}"`;
    await sendMail({
      to: message.email,
      subject: `Invitation to join ${org} on ctxflow`,
      text: `You were invited to join ${org} on ctxflow as ${message.role}.\n\nAccept the invitation: ${message.url}\n\nThe invitation expires in 48 hours.`,
    });
  } catch (error) {
    log.error("auth: could not send the invitation", {}, error);
    throw new MailDeliveryError(
      "We could not send the invitation email. Try again later.",
    );
  }
}
