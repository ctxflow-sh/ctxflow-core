<script setup lang="ts">
/** Omissions of a turn with the evidence that proves each one; unavailable kinds say why. */
import { FileSearch } from "@lucide/vue";
import type { EnvironmentCapabilities } from "#shared/capabilities";
import {
  OMISSION_CATALOG,
  OMISSION_KINDS,
  type Omission,
  type OmissionKind,
} from "#shared/omissions";
import { Badge } from "@/components/ui/badge";
import MissingSignalGroups from "@/components/views/MissingSignalGroups.vue";
import UnavailableBanner from "@/components/views/UnavailableBanner.vue";
import { groupBySignal, groupedCodes } from "@/lib/signals";

const props = defineProps<{
  omissions: Omission[];
  /** Kinds the environment cannot compute, with the reason. */
  unavailable: { kind: OmissionKind; reason: string | null }[];
  /**
   * Signals of the environment. With it, the kinds that miss a signal fold into one line per
   * signal, unless no kind is available (then every kind keeps its banner).
   */
  caps?: EnvironmentCapabilities;
}>();

const groups = computed(() =>
  props.caps === undefined || props.unavailable.length >= OMISSION_KINDS.length
    ? []
    : groupBySignal(
        props.caps,
        props.unavailable.map((u) => ({
          code: u.kind,
          label: OMISSION_CATALOG[u.kind].label,
          requires: OMISSION_CATALOG[u.kind].requires,
        })),
      ),
);
const ungrouped = computed(() => {
  const hidden = groupedCodes(groups.value);
  return props.unavailable.filter((u) => !hidden.has(u.kind));
});
</script>

<template>
  <section class="flex flex-col gap-3" data-testid="omission-list">
    <div
      v-for="o in omissions"
      :key="`${o.kind}-${o.subject}`"
      class="rounded-lg border border-border bg-card p-3"
      data-testid="omission-item"
      :data-kind="o.kind"
      :data-confidence="o.confidence"
    >
      <div class="flex flex-wrap items-center gap-2">
        <Badge :variant="o.kind === 'tool_failed' ? 'destructive' : 'soft'">{{
          OMISSION_CATALOG[o.kind].label
        }}</Badge>
        <Badge
          v-if="o.confidence === 'low'"
          variant="outline"
          data-testid="omission-low-confidence"
          >Low confidence</Badge
        >
        <code class="font-mono text-xs">{{ o.subject }}</code>
      </div>
      <p
        class="mt-2 text-[13px] leading-snug"
        :class="
          o.kind === 'stale_context'
            ? 'text-foreground'
            : 'text-muted-foreground'
        "
      >
        {{ o.reason }}
        <template v-if="o.confidence === 'low'">
          (Not counted: the evidence allows another reading.)</template
        >
      </p>
      <div
        class="mt-2 flex flex-wrap items-center gap-1.5 font-mono text-[11px] text-muted-foreground"
        data-testid="omission-evidence"
      >
        <FileSearch class="size-3.5" aria-hidden="true" />
        <Badge
          v-if="o.kind === 'stale_context'"
          variant="outline"
          class="px-1.5 py-0 font-mono text-[10px]"
          data-testid="omission-reason-code"
          >{{ o.reasonCode }}</Badge
        >
        <span
          v-for="id in o.evidence.toolCallIds"
          :key="`t${id}`"
          title="Evidence: the tool call with this id"
          >tool_call #{{ id }}</span
        >
        <span
          v-for="id in o.evidence.contextItemIds"
          :key="`c${id}`"
          title="Evidence: the retrieved chunk or record with this id"
          >context_item #{{ id }}</span
        >
        <span
          v-for="id in o.evidence.usageAssessmentIds"
          :key="`u${id}`"
          title="Evidence: the usage verdict with this id"
          >assessment #{{ id }}</span
        >
        <span title="Ids of the stored span events that prove this omission"
          >events {{ o.evidence.evidenceIds.join(", ") }}</span
        >
      </div>
    </div>
    <p
      v-if="
        omissions.length === 0 && unavailable.length < OMISSION_KINDS.length
      "
      class="text-sm text-muted-foreground"
      data-testid="omission-none"
    >
      No omissions in this turn.
    </p>
    <MissingSignalGroups
      :groups="groups"
      noun="omission kinds"
      part="omissions"
      testid="group-omissions"
    />
    <UnavailableBanner
      v-for="u in ungrouped"
      :key="u.kind"
      compact
      :what="OMISSION_CATALOG[u.kind].label"
      :reason="u.reason"
      testid="omission-unavailable"
    />
  </section>
</template>
