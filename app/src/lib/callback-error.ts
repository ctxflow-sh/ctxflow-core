const TOKEN_ERRORS = new Set([
  "INVALID_TOKEN",
  "EXPIRED_TOKEN",
  "ATTEMPTS_EXCEEDED",
]);
/** OAuth refused for an unverified provider email: a new user (the auth service) or a link to an existing one. */
const OAUTH_UNVERIFIED = new Set([
  "unable_to_create_user",
  "account_not_linked",
]);

/** The error code a sign-in or sign-up page shows for the `?error=` a callback came back with: token errors map to "expired". */
export function callbackErrorCode(code: string): string {
  if (TOKEN_ERRORS.has(code)) return "expired";
  return OAUTH_UNVERIFIED.has(code) ? "unverified_email" : code;
}
