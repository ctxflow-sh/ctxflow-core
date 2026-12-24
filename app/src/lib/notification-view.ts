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
};

/** How long a deleted condition stays hidden, by the first part of its kind. */
const HIDDEN_UNTIL: Readonly<Record<string, string>> = {
  quota: "next month",
  license: "the date changes",
  rebuild: "the next rebuild",
  email: "you change your email",
};

/** What the Undo notice says of a deleted condition; undefined for an event, which does not come back. */
export function hiddenUntil(item: NotificationItemData): string | undefined {
  const until = HIDDEN_UNTIL[item.kind.split(".")[0] ?? ""];
  return item.type === "condition" && until !== undefined
    ? `Hidden until ${until}.`
    : undefined;
}
