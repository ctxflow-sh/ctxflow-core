<script setup lang="ts">
/**
 * One line when the usage evaluator received turns it could not evaluate because their text was
 * removed before it (S7). State first; the cause and the fix are behind the (i), with the link to
 * the guide. The count is outside every metric: `used` and `assessed` do not move.
 */
import { TriangleAlert } from "@lucide/vue";
import type { EnvironmentCapabilities } from "#shared/capabilities";
import InfoPopover from "@/components/views/InfoPopover.vue";
import { formatDay } from "@/lib/format";

const props = defineProps<{ caps?: EnvironmentCapabilities }>();

/** Shown only while it is the latest news: once S7 sees a newer event the cause is fixed. */
const unevaluated = computed(() => {
  const s7 = props.caps?.signals.find((c) => c.signal === "S7");
  const u = s7?.unevaluated ?? null;
  if (u === null) return null;
  return s7?.lastSeen == null || new Date(u.lastSeen) > new Date(s7.lastSeen)
    ? u
    : null;
});
</script>

<template>
  <p
    v-if="unevaluated !== null"
    class="flex flex-wrap items-center gap-x-2 gap-y-1 rounded-md border border-warning/60 bg-warning/5 px-3 py-1.5 text-[13px] text-warning"
    data-testid="unevaluated-signal"
    :data-reason="unevaluated.reason"
  >
    <TriangleAlert class="size-3.5 shrink-0" aria-hidden="true" />
    <span data-testid="unevaluated-count"
      >{{ unevaluated.turns }}
      {{ unevaluated.turns === 1 ? "turn" : "turns" }} not evaluated: no text ·
      last {{ formatDay(unevaluated.lastSeen) }}</span
    >
    <InfoPopover
      label="turns not evaluated"
      text="The text was removed before usage was scored, so these turns count in neither used nor assessed. With custody, score usage where the text still is: CTXFLOW_CUSTODY=collector sends the text to your collector, which scores it."
      :docs-path="unevaluated.docsPath"
      testid="unevaluated-info"
    />
  </p>
</template>
