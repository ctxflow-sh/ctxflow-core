// SPDX-License-Identifier: LicenseRef-ctxflow-SUL
/** What the single sign-on page says for the errors of its operations. */
import { errorEnvelopeCode, errorMessage } from "@/lib/errors";
import type {
  SsoDiscoveryFailedError,
  SsoDomainNotAllowedError,
  SsoDomainNotVerifiedError,
  SsoDomainTakenError,
} from "@/generated/api/types.gen";

type SsoErrorCode = (
  | SsoDiscoveryFailedError
  | SsoDomainNotAllowedError
  | SsoDomainNotVerifiedError
  | SsoDomainTakenError
)["code"];

const SSO_MESSAGES: Readonly<Record<SsoErrorCode, string>> = {
  SSO_DISCOVERY_FAILED:
    "We could not read the OpenID configuration at this URL. Check the issuer URL, or ask your instance operator to allow a private identity provider.",
  SSO_DOMAIN_NOT_ALLOWED:
    "Use your organization's own domain, such as example.com. Public email domains such as gmail.com can't be used.",
  SSO_DOMAIN_TAKEN: "Another organization already verified this domain.",
  SSO_DOMAIN_NOT_VERIFIED:
    "The TXT record was not found yet. DNS changes can take a few minutes.",
};

/** The text of a failed single sign-on call: its own for a code of the feature, else the usual one. */
export function ssoErrorMessage(error: unknown, fallback: string): string {
  const code = errorEnvelopeCode(error);
  const own = Object.entries(SSO_MESSAGES).find(([known]) => known === code);
  return own?.[1] ?? errorMessage(error, fallback);
}
