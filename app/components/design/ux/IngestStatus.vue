<script setup lang="ts">
/**
 * M5: the ingest status line of an environment, one phrase with the state glyph. "receiving ·
 * 2 min ago", "silent 7 days", "rejected: key revoked → Keys", "waiting for data", "no key → Keys".
 * `compact` drops the words that the mobile bar has no room for.
 */
import type { RouteLocationRaw } from "vue-router";
import StatusDot from "@/components/design/ux/StatusDot.vue";
import { TONE_TEXT } from "@/design/ux-p1";
import { INGEST_TONE, MOCK_NOW, type EnvironmentStatus } from "@/design/ux-p3";
import { REJECTION_LABEL, formatAgo } from "@/lib/api-keys";
import { formatDateTime } from "@/lib/format";

const props = defineProps<{
  status: EnvironmentStatus;
  keysTo: RouteLocationRaw;
  compact?: boolean;
  /** No "→ Keys" link: the line sits inside another link (project page rows). */
  linkless?: boolean;
}>();

const DAY_MS = 86_400_000;
const text = computed(() => {
  const s = props.status;
  const last = s.lastEventAt;
  switch (s.state) {
    case "receiving":
      return props.compact
        ? formatAgo(last ?? "", MOCK_NOW)
        : `receiving · ${formatAgo(last ?? "", MOCK_NOW)}`;
    case "silent": {
      const days = Math.floor((MOCK_NOW - Date.parse(last ?? "")) / DAY_MS);
      return props.compact ? `silent ${days} d` : `silent ${days} days`;
    }
    case "rejected":
      return props.compact
        ? "rejected"
        : `rejected: key ${s.rejection === null ? "" : REJECTION_LABEL[s.rejection.reason]}`;
    case "waiting":
      return props.compact ? "waiting" : "waiting for data";
    case "no_key":
      return "no key";
  }
  return "";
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
  >
    <StatusDot :state="status.state" />
    <span
      :class="
        status.state === 'receiving'
          ? 'text-muted-foreground'
          : TONE_TEXT[INGEST_TONE[status.state]]
      "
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
