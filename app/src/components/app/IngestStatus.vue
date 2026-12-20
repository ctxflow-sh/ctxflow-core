<script setup lang="ts">
/**
 * The ingest status line of an environment. Agent and ingestion apart: "Agent ● 2 min ago ·
 * Ingestion ● 5 min ago", "Agent ◌ no data for 7 days · Ingestion ● 5 min ago"; the ingestion part is
 * left out when it never sent anything. `rejected` and `no key` come from the keys and replace
 * both: "rejected: key revoked → Keys". `compact` (mobile bar, menus) shows the worst of the two
 * dots and the short word of that side; both states stay in the text for screen readers. `now` is
 * null until the page has mounted, so the first render and the render after mount agree.
 */
import { RouterLink } from "vue-router";
import { computed } from "vue";
import type { RouteLocationRaw } from "vue-router";
import {
  ingestTone,
  sideTone,
  type IngestState,
  type SideState,
} from "#shared/environment-status";
import StatusDot from "@/components/app/StatusDot.vue";
import { REJECTION_LABEL, formatAgo } from "@/lib/api-keys";
import { formatDateTime, plural } from "@/lib/format";
import { TONE_TEXT } from "@/lib/state-tone";
import type {
  EnvironmentsSideBody as SideStatus,
  EnvironmentsStatusBody as EnvironmentStatus,
} from "@/generated/api/types.gen";

const props = defineProps<{
  status: EnvironmentStatus;
  now: number | null;
  keysTo: RouteLocationRaw;
  compact?: boolean;
  /** No "→ Keys" link: the line sits inside another link. */
  linkless?: boolean;
  /** Announce changes to assistive technology (the bar; not the menu rows). */
  live?: boolean;
}>();

const DAY_MS = 86_400_000;
type SideName = "agent" | "ingestion";
const LABEL: Record<SideName, string> = {
  agent: "Agent",
  ingestion: "Ingestion",
};

/** What one side says: "2 min ago", "no data for 7 days" (short: "no data 7 d"), "waiting". */
function sayOf(side: SideStatus, short: boolean): string {
  if (side.state === "waiting") return "waiting";
  if (side.lastEventAt === null || props.now === null)
    return side.state === "silent" ? "no data" : "receiving";
  if (side.state === "receiving") return formatAgo(side.lastEventAt, props.now);
  const days = Math.floor((props.now - Date.parse(side.lastEventAt)) / DAY_MS);
  return short ? `no data ${days} d` : `no data for ${plural(days, "day")}`;
}

/** The sides that exist, in line order. */
const sides = computed(() => {
  const s = props.status;
  const list: { name: SideName; side: SideStatus }[] = [
    { name: "agent", side: s.agent },
  ];
  if (s.ingestion !== null) list.push({ name: "ingestion", side: s.ingestion });
  return list.map(({ name, side }) => ({
    name,
    side,
    tone: sideTone(side.state, s.kind, name),
    say: sayOf(side, props.compact === true),
  }));
});

const RANK: Record<SideState, number> = { silent: 3, waiting: 2, receiving: 1 };
/** The side that reads worst (agent on a tie): the one dot of the compact form. */
const worst = computed(() => {
  const [first] = sides.value;
  if (first === undefined)
    throw new Error("an ingest status has an agent side");
  return sides.value.reduce(
    (a, b) => (RANK[b.side.state] > RANK[a.side.state] ? b : a),
    first,
  );
});

/** The keys decide: the line is one phrase for both sides. */
const blocked = computed(
  () => props.status.state === "rejected" || props.status.state === "no_key",
);
const blockedText = computed(() => {
  const s = props.status;
  if (s.state === "no_key") return "no key";
  if (props.compact === true) return "rejected";
  return `rejected: key ${s.rejection === null ? "" : REJECTION_LABEL[s.rejection.reason]}`;
});
const tone = computed(() => ingestTone(props.status.state, props.status.kind));
const dotState = computed<IngestState>(() =>
  blocked.value ? props.status.state : worst.value.side.state,
);
const dotTone = computed(() => (blocked.value ? tone.value : worst.value.tone));
/**
 * Text for screen readers and the live region: states only, never relative times, so it changes
 * when a state changes and not at every clock tick.
 */
const spoken = computed(() =>
  blocked.value
    ? blockedText.value
    : sides.value.map((s) => `${LABEL[s.name]} ${s.side.state}`).join(", "),
);
const linksKeys = computed(
  () => blocked.value && props.compact !== true && props.linkless !== true,
);
const title = computed(() =>
  props.status.lastEventAt === null
    ? undefined
    : `Last agent data ${formatDateTime(props.status.lastEventAt)}`,
);
</script>

<template>
  <span
    class="inline-flex items-center gap-1.5 text-sm whitespace-nowrap tabular-nums"
    :title="title"
    :role="live ? 'status' : undefined"
    :aria-live="live ? 'polite' : undefined"
    data-testid="ingest-status"
    :data-state="status.state"
    :data-tone="tone"
  >
    <span class="sr-only">{{ spoken }}</span>
    <template v-if="blocked">
      <StatusDot :state="dotState" :tone="dotTone" />
      <span
        :class="TONE_TEXT[tone]"
        aria-hidden="true"
        data-testid="ingest-status-text"
        >{{ blockedText }}</span
      >
    </template>
    <template v-else-if="compact">
      <StatusDot :state="dotState" :tone="dotTone" />
      <span
        :class="
          worst.side.state === 'receiving'
            ? 'text-muted-foreground'
            : TONE_TEXT[worst.tone]
        "
        aria-hidden="true"
        data-testid="ingest-status-text"
        >{{ worst.say }}</span
      >
    </template>
    <template v-else>
      <template v-for="(s, i) in sides" :key="s.name">
        <span v-if="i > 0" class="text-muted-foreground/60" aria-hidden="true"
          >·</span
        >
        <span
          class="inline-flex items-center gap-1.5"
          aria-hidden="true"
          :data-testid="`ingest-${s.name}`"
          :data-state="s.side.state"
        >
          <span class="text-muted-foreground">{{ LABEL[s.name] }}</span>
          <StatusDot :state="s.side.state" :tone="s.tone" />
          <span
            :class="
              s.side.state === 'receiving'
                ? 'text-muted-foreground'
                : TONE_TEXT[s.tone]
            "
            >{{ s.say }}</span
          >
        </span>
      </template>
    </template>
    <RouterLink
      v-if="linksKeys"
      :to="keysTo"
      class="text-primary underline-offset-2 hover:underline"
      data-testid="ingest-status-keys"
      >→ Keys</RouterLink
    >
  </span>
</template>
