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
const text = computed(() => {
  const s = props.status;
  const last = s.lastEventAt;
  const ago =
    last === null || props.now === null ? null : formatAgo(last, props.now);
  switch (s.state) {
    case "receiving":
      if (ago === null) return props.compact ? "" : "receiving";
      return props.compact ? ago : `receiving · ${ago}`;
    case "silent": {
      if (last === null || props.now === null) return "silent";
      const days = Math.floor((props.now - Date.parse(last)) / DAY_MS);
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
    default:
      return "";
  }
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
