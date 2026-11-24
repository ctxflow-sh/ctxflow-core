import { APIError } from "better-auth/api";
import { sendMail } from "../mail";
import { log } from "../log";

/** Payload handed to the magic-link sender by the auth plugin. */
export interface MagicLinkMessage {
  email: string;
  url: string;
}

/** Sends the sign-in link; a delivery failure is logged and answered with a generic error. */
export async function sendMagicLink({
  email,
  url,
}: MagicLinkMessage): Promise<void> {
  try {
    await sendMail({
      to: email,
      subject: "Your ctxflow sign-in link",
      text: `Sign in to ctxflow: ${url}\n\nThe link expires in 5 minutes and works once. If you did not ask for it, ignore this email.`,
    });
  } catch (error) {
    log.error("auth: could not send the magic link", {}, error);
    throw new APIError("INTERNAL_SERVER_ERROR", {
      message: "We could not send the sign-in email. Try again later.",
    });
  }
}
