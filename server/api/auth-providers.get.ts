import { enabledSocialProviders } from "../auth";

/** Which optional sign-in methods are configured (`{ google, github }`), for the login screen. */
export default defineEventHandler(() => enabledSocialProviders());
