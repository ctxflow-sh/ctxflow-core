import { sendMail } from "../mail";
import { log } from "../log";
import { MailDeliveryError } from "./mail-delivery-error";

/** Payload handed to the delete-account sender by Better Auth. */
export interface DeleteAccountMessage {
  email: string;
  /** Absolute URL that deletes the account when opened by the signed-in user. */
  url: string;
}

/** Sends the confirmation link of an account delete; a delivery failure is logged and answered with a generic error. */
export async function sendDeleteAccount({
  email,
  url,
}: DeleteAccountMessage): Promise<void> {
  try {
    await sendMail({
      to: email,
      subject: "Confirm the deletion of your ctxflow account",
      text: `Confirm the deletion of your ctxflow account: ${url}\n\nOpen the link while you are signed in. Your login is deleted at once, and organizations where you are the only member are deleted with it. The link expires in 24 hours. If you did not ask for it, ignore this email.`,
    });
  } catch (error) {
    log.error("auth: could not send the delete-account link", {}, error);
    throw new MailDeliveryError(
      "We could not send the confirmation email. Try again later.",
    );
  }
}
