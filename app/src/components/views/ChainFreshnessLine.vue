<script setup lang="ts">
/**
 * Freshness of the chain of an item when it was read: one line with a state icon and
 * a word (never colour alone), the reason, and how many links have no version; and the failed steps of the
 * runs of the chain whose inputs did not get through. Shows the chain it is given.
 */

import { computed } from "vue";
import { CircleCheck, CircleHelp, FileClock } from "@lucide/vue";
import type { Component } from "vue";
import { displayName } from "#shared/display-name";
import { CHAIN_REASON_TEXT } from "#shared/provenance";
import AlertLine from "@/components/views/AlertLine.vue";
import { plural } from "@/lib/format";
import { artifactName } from "@/lib/provenance-graph";
import { TONE_TEXT, type StateTone } from "@/lib/state-tone";
import type {
  AnalyticsChainFreshness as ChainFreshness,
  AnalyticsProvenanceGraph as ProvenanceGraph,
} from "@/generated/api/types.gen";

const props = defineProps<{
  freshness: ChainFreshness;
  /** The graph the verdict is about: it names the stale links that are in it. */
  nodes: ProvenanceGraph["nodes"];
}>();

const LOOK: Record<
  ChainFreshness["state"],
  { icon: Component; tone: StateTone }
> = {
  current: { icon: CircleCheck, tone: "ok" },
  stale: { icon: FileClock, tone: "attention" },
  unknown: { icon: CircleHelp, tone: "neutral" },
};
const look = computed(() => LOOK[props.freshness.state]);
/** Names of the stale links the graph shows. */
const staleNames = computed(() =>
  props.freshness.staleNodeIds.flatMap((id) => {
    const node = props.nodes.find((candidate) => candidate.id === id);
    return node?.type === "artifact" ? [artifactName(node)] : [];
  }),
);
const gapText = computed(() =>
  props.freshness.gaps
    .map(
      (g) =>
        `${displayName({ kind: "step", name: g.name }).label} · ${plural(g.notThrough, "input")} did not get through`,
    )
    .join("; "),
);
</script>

<template>
  <div class="flex flex-col gap-2" data-testid="chain-freshness">
    <p
      class="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm"
      data-testid="chain-state"
      :data-state="freshness.state"
      :data-reason="freshness.reason"
    >
      <component
        :is="look.icon"
        :class="['size-4 shrink-0', TONE_TEXT[look.tone]]"
        aria-hidden="true"
      />
      <span class="text-muted-foreground">At the read:</span>
      <span class="font-medium">{{ freshness.state }}</span>
      <span class="text-muted-foreground"
        >· {{ CHAIN_REASON_TEXT[freshness.reason]
        }}<template v-if="staleNames.length > 0">
          ({{ staleNames.join(", ") }})</template
        ></span
      >
      <span
        v-if="freshness.unjudged > 0"
        class="text-muted-foreground"
        data-testid="chain-unjudged"
        >· {{ plural(freshness.unjudged, "link") }} without version</span
      >
    </p>
    <AlertLine v-if="freshness.gaps.length > 0" tone="attention">
      <span data-testid="chain-gaps"
        >{{ plural(freshness.gaps.length, "failed step") }} in this chain's
        runs: {{ gapText }}.</span
      >
    </AlertLine>
  </div>
</template>
