const TERMS_URL_ENV = "CTXFLOW_LEGAL_TERMS_URL";
const PRIVACY_URL_ENV = "CTXFLOW_LEGAL_PRIVACY_URL";
const TERMS_VERSION_ENV = "CTXFLOW_LEGAL_TERMS_VERSION";

/** Legal links shown on the sign-in screen. `privacyUrl` is empty when not configured. */
export interface LegalLinks {
  termsUrl: string;
  privacyUrl: string;
  termsVersion: string;
}

function httpUrl(name: string, value: string): string {
  let protocol: string;
  try {
    protocol = new URL(value).protocol;
  } catch {
    throw new Error(`${name} must be an http(s) URL`);
  }
  if (protocol !== "http:" && protocol !== "https:") {
    throw new Error(`${name} must be an http(s) URL`);
  }
  return value;
}

/**
 * Terms and privacy links read from the environment at call time, `null` when
 * `CTXFLOW_LEGAL_TERMS_URL` is unset (no acceptance required). Throws when a URL is not http(s)
 * or the terms URL is set without `CTXFLOW_LEGAL_TERMS_VERSION`, so a typo fails at boot.
 */
export function legalLinks(
  env: NodeJS.ProcessEnv = process.env,
): LegalLinks | null {
  const termsUrl = env[TERMS_URL_ENV]?.trim() ?? "";
  const privacyUrl = env[PRIVACY_URL_ENV]?.trim() ?? "";
  const termsVersion = env[TERMS_VERSION_ENV]?.trim() ?? "";
  if (privacyUrl !== "") httpUrl(PRIVACY_URL_ENV, privacyUrl);
  if (termsUrl === "") return null;
  httpUrl(TERMS_URL_ENV, termsUrl);
  if (termsVersion === "") {
    throw new Error(
      `${TERMS_VERSION_ENV} is required when ${TERMS_URL_ENV} is set`,
    );
  }
  return { termsUrl, privacyUrl, termsVersion };
}
