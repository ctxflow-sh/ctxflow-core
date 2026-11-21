import { isGoogleEnabled } from "../auth";

/** Which optional sign-in methods are configured, for the login screen. */
export default defineEventHandler(() => ({ google: isGoogleEnabled() }));
