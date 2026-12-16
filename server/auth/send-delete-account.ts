import { mailConfigured, sendMail } from "../mail";
import { log } from "../log";
import {
  MailDeliveryError,
  MailNotConfiguredError,
} from "./mail-delivery-error";

/** Payload handed to the delete-account sender by Better Auth. */
export interface DeleteAccountMessage {
  email: string;
  /** Absolute URL that deletes the account when opened by the signed-in user. */
  url: string;
}

/** The refusal of an account delete on an instance with no mail transport: the confirmation goes by email. */
export function deleteAccountMailError(): MailNotConfiguredError {
  return new MailNotConfiguredError(
    "Deleting an account needs email to confirm it, and this instance has no mail configured.",
  );
}

/** Sends the confirmation link of an account delete; a delivery failure is logged and answered with a generic error. Fails with `MailNotConfiguredError` when the instance has no mail transport. */
export async function sendDeleteAccount({
  email,
  url,
}: DeleteAccountMessage): Promise<void> {
  if (!mailConfigured()) {
    throw deleteAccountMailError();
  }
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
