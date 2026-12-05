/** View model of the license screen. The server resolves the state; the UI only shows it. */

/** A catalog feature: internal name plus its display label. */
export interface LicenseFeature {
  name: string;
  label: string;
}

export type LicenseState = "community" | "active" | "grace" | "expired";

export interface LicenseView {
  state: LicenseState;
  /** Plan name from the cert. */
  plan?: string;
  /** Active features. */
  features: LicenseFeature[];
  /** Display strings, already formatted by the server. */
  exp?: string;
  subEnd?: string;
  lastRenewal?: string;
  /** True when `sub_end` is closer than 30 days (state `active`). */
  subEndSoon?: boolean;
}

export interface LimitUsage {
  name: string;
  used: number;
  /** `null` means no limit. */
  limit: number | null;
}

export type ActivationState =
  "loading" | "success" | "invalid" | "full" | "cancelled" | "network";
