/** View helpers of the license screens. The server resolves the state; the UI only shows it. */
import { z } from "zod";
import type { LicenseState } from "#shared/license";

/** A paid feature: internal name plus its display label. */
export interface LicenseFeature {
  name: string;
  label: string;
}

/** What the app-wide license banner says. */
export type LicenseBannerKind = "sub_end" | "grace" | "expired";

/** Outcome of the email-link activation page. */
export type ActivationState =
  "loading" | "success" | "invalid" | "full" | "cancelled" | "network";

export const STATE_LABEL: Record<LicenseState, string> = {
  unlicensed: "Not licensed",
  active: "Active",
  grace: "Grace period",
  expired: "Expired",
};

export const STATE_DOT: Record<LicenseState, string> = {
  unlicensed: "bg-muted-foreground",
  active: "bg-success",
  grace: "bg-warning",
  expired: "bg-destructive",
};

const DAY = new Intl.DateTimeFormat("en-GB", {
  timeZone: "UTC",
  day: "numeric",
  month: "short",
  year: "numeric",
});

/** `5 Dec 2026` (UTC) from epoch seconds. */
export function formatEpochDay(seconds: number): string {
  return DAY.format(new Date(seconds * 1000));
}

/** Label of a feature: the catalog label when known, else its name. */
export function featureOf(
  name: string,
  labels: Readonly<Record<string, string>>,
): LicenseFeature {
  return { name, label: labels[name] ?? name };
}

/** A failed `$fetch`: the error carries the response body, whose `data.reason` is a stable code. */
const failureBody = z.object({
  data: z.object({ data: z.object({ reason: z.string() }) }),
});

/** The stable failure code (call failure or cert rejection) of a failed license request, if it has one. */
function failureReason(error: unknown): string | null {
  const parsed = failureBody.safeParse(error);
  return parsed.success ? parsed.data.data.data.reason : null;
}

const REASON_COPY: Record<string, string> = {
  invalid_credential: "The key was not accepted.",
  max_instances:
    "This license is already active on its maximum number of instances.",
  license_cancelled: "This license was cancelled.",
  unreachable: "Cannot reach the license server.",
  bad_grant: "The license server sent an answer this instance cannot use.",
  older_cert: "A newer certificate is already installed.",
  busy: "Another request is in progress. Try again in a moment.",
  lease_lost: "Another request is in progress. Try again in a moment.",
  not_activated: "This instance has no license to renew yet.",
  not_found: "The license server has no license for this organization.",
  malformed: "This is not a certificate.",
  bad_signature: "The signature of the certificate is not valid.",
  wrong_instance: "This certificate is for a different instance.",
  wrong_scope: "This certificate has the wrong scope.",
  wrong_org: "This certificate is for a different organization.",
};

/** A short message for a failed license call. */
export function licenseErrorMessage(error: unknown): string {
  const reason = failureReason(error);
  return (
    (reason !== null ? REASON_COPY[reason] : undefined) ??
    (reason !== null
      ? "The certificate was rejected."
      : "Something went wrong. Try again.")
  );
}

/** Outcome of the activation page for a failed call. */
export function activationFailure(
  error: unknown,
): Exclude<ActivationState, "loading" | "success"> {
  switch (failureReason(error)) {
    case "invalid_credential":
      return "invalid";
    case "max_instances":
      return "full";
    case "license_cancelled":
      return "cancelled";
    default:
      return "network";
  }
}

/** Why a request was refused for the plan: a feature that is off, or a limit that is reached. */
export type GateReason =
  | { kind: "feature"; feature: string }
  | { kind: "limit"; limit: string; max: number };

const gateBody = z.object({
  data: z.object({
    data: z.discriminatedUnion("code", [
      z.object({
        code: z.literal("feature_not_licensed"),
        feature: z.string(),
      }),
      z.object({
        code: z.literal("limit_reached"),
        limit: z.string(),
        max: z.number(),
      }),
    ]),
  }),
});

/** Reads a 403 `feature_not_licensed` or a 409 `limit_reached` from a failed request; null for any other error. */
export function gateReason(error: unknown): GateReason | null {
  const parsed = gateBody.safeParse(error);
  if (!parsed.success) return null;
  const body = parsed.data.data.data;
  return body.code === "feature_not_licensed"
    ? { kind: "feature", feature: body.feature }
    : { kind: "limit", limit: body.limit, max: body.max };
}
