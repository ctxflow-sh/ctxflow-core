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
