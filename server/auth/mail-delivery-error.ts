/** A mail of the auth flows could not be delivered; `message` is what the caller may be told. */
export class MailDeliveryError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "MailDeliveryError";
  }
}
