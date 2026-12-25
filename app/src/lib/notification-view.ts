import type { Component } from "vue";
import { Info, OctagonAlert, TriangleAlert } from "@lucide/vue";
import type { NotificationsNotificationBody } from "@/generated/api/types.gen";

/** One notification as the server sends it. */
export type NotificationItemData = NotificationsNotificationBody;

export type NotificationSeverity = NotificationItemData["severity"];

/** The icon and its color for each severity; the label is read by screen readers. */
export const SEVERITY_VIEW: Readonly<
  Record<
    NotificationSeverity,
    { icon: Component; class: string; label: string }
  >
> = {
  info: { icon: Info, class: "text-primary", label: "Info" },
  warning: { icon: TriangleAlert, class: "text-warning", label: "Warning" },
  critical: {
    icon: OctagonAlert,
    class: "text-destructive",
    label: "Critical",
  },
};

/** The severities a list can be narrowed to, the most serious first. */
export const SEVERITIES: readonly NotificationSeverity[] = [
  "critical",
  "warning",
  "info",
];

/** The count on the bell: `9+` above nine. */
export function bellCount(unread: number): string {
  return unread > 9 ? "9+" : String(unread);
}

/** Why a blocking notification offers no archive and no delete, by kind. */
export const BLOCKING_REASON: Readonly<Record<string, string>> = {
  "quota.cap": "Stays here until ingest resumes",
  "license.expired": "Stays here until the license is renewed",
  "version.security": "Stays here until the server is upgraded",
};

/** How long a deleted or archived condition stays out, by its kind or else by the first part of it. */
const HIDDEN_UNTIL: Readonly<Record<string, string>> = {
  quota: "Hidden until next month.",
  license: "Hidden until the date changes.",
  rebuild: "Hidden until an upgrade needs a new rebuild.",
  email: "Hidden. You can still confirm your email from Account.",
  version: "Hidden until the next release.",
  "version.advisory": "Hidden until the next release or a new advisory.",
};

/** What is said of a deleted or archived condition; undefined for an event, which does not come back. */
export function hiddenUntil(item: NotificationItemData): string | undefined {
  return item.type === "condition"
    ? (HIDDEN_UNTIL[item.kind] ?? HIDDEN_UNTIL[item.kind.split(".")[0] ?? ""])
    : undefined;
}
