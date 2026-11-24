<script setup lang="ts">
/** Omissions of a turn with the evidence that proves each one; unavailable kinds say why. */
import { FileSearch } from "@lucide/vue";
import {
  OMISSION_CATALOG,
  OMISSION_KINDS,
  type Omission,
  type OmissionKind,
} from "#shared/omissions";
import { Badge } from "@/components/ui/badge";
import UnavailableBanner from "@/components/views/UnavailableBanner.vue";

defineProps<{
  omissions: Omission[];
  /** Kinds the environment cannot compute, with the reason. */
  unavailable: { kind: OmissionKind; reason: string | null }[];
}>();
</script>

<template>
  <section class="flex flex-col gap-3" data-testid="omission-list">
    <div
      v-for="o in omissions"
      :key="`${o.kind}-${o.subject}`"
      class="rounded-lg border border-border bg-card p-3"
      data-testid="omission-item"
      :data-kind="o.kind"
    >
      <div class="flex flex-wrap items-center gap-2">
        <Badge :variant="o.kind === 'tool_failed' ? 'destructive' : 'soft'">{{
          OMISSION_CATALOG[o.kind].label
        }}</Badge>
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
    <UnavailableBanner
      v-for="u in unavailable"
      :key="u.kind"
      compact
      :what="OMISSION_CATALOG[u.kind].label"
      :reason="u.reason"
      testid="omission-unavailable"
    />
  </section>
</template>
