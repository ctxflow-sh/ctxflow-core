<script setup lang="ts">
/**
 * The ingest status line of an environment, one phrase with the state glyph: "receiving · 2 min
 * ago", "silent 7 days", "rejected: key revoked → Keys", "waiting for data", "no key → Keys".
 * `compact` drops the words the mobile bar has no room for. `now` is null until the page has
 * mounted, so the server render and the first client render agree.
 */
import type { RouteLocationRaw } from "vue-router";
import { ingestTone, type EnvironmentStatus } from "#shared/environment-status";
import StatusDot from "@/components/app/StatusDot.vue";
import { REJECTION_LABEL, formatAgo } from "@/lib/api-keys";
import { formatDateTime } from "@/lib/format";
import { TONE_TEXT } from "@/lib/state-tone";

const props = defineProps<{
  status: EnvironmentStatus;
  now: number | null;
  keysTo: RouteLocationRaw;
  compact?: boolean;
  /** No "→ Keys" link: the line sits inside another link. */
  linkless?: boolean;
}>();

const DAY_MS = 86_400_000;
/** Words of the line per state; `compact` is the short form of the mobile bar. */
function wordOf(s: EnvironmentStatus, compact: boolean): string {
  switch (s.state) {
    case "receiving":
      return "receiving";
    case "silent":
      return "silent";
    case "rejected": {
      if (compact) return "rejected";
      const why =
        s.rejection === null ? "" : REJECTION_LABEL[s.rejection.reason];
      return `rejected: key ${why}`;
    }
    case "waiting":
      return compact ? "waiting" : "waiting for data";
    default:
      return "no key";
  }
}
/** The time part: "2 min ago" for receiving, "7 days" for silent; null until the clock exists. */
function timePart(
  s: EnvironmentStatus,
  now: number | null,
  compact: boolean,
): string | null {
  if (s.lastEventAt === null || now === null) return null;
  if (s.state === "receiving") return formatAgo(s.lastEventAt, now);
  if (s.state !== "silent") return null;
  const days = Math.floor((now - Date.parse(s.lastEventAt)) / DAY_MS);
  return compact ? `${days} d` : `${days} days`;
}
const text = computed(() => {
  const s = props.status;
  const time = timePart(s, props.now, props.compact === true);
  const word = wordOf(s, props.compact === true);
  if (s.state === "receiving") {
    if (time === null) return props.compact ? "" : word;
    return props.compact ? time : `${word} · ${time}`;
  }
  return time === null ? word : `${word} ${time}`;
});
const linksKeys = computed(
  () => props.status.state === "rejected" || props.status.state === "no_key",
);
const title = computed(() =>
  props.status.lastEventAt === null
    ? undefined
    : `Last data ${formatDateTime(props.status.lastEventAt)}`,
);
</script>

<template>
  <span
    class="inline-flex items-center gap-1.5 text-sm whitespace-nowrap tabular-nums"
    :title="title"
    data-testid="ingest-status"
    :data-state="status.state"
    :data-tone="ingestTone(status.state, status.kind)"
  >
    <StatusDot :state="status.state" :kind="status.kind" />
    <span
      :class="
        status.state === 'receiving'
          ? 'text-muted-foreground'
          : TONE_TEXT[ingestTone(status.state, status.kind)]
      "
      data-testid="ingest-status-text"
      >{{ text }}</span
    >
    <NuxtLink
      v-if="linksKeys && !compact && !linkless"
      :to="keysTo"
      class="text-primary underline-offset-2 hover:underline"
      data-testid="ingest-status-keys"
      >→ Keys</NuxtLink
    >
  </span>
</template>
