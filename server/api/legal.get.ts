import { legalLinks } from "../utils/legal";

/** Terms and privacy links the login screen asks the user to accept; `null` when none are required. */
export default defineEventHandler(() => legalLinks());
