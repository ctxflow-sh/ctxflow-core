<script setup lang="ts">
/**
 * One line on the chunks retrieved that declare no source (`source_id`): how many of the total, and
 * how to attribute them. `listedLast` adds where the group is listed (it is not on this page).
 */

import { computed } from "vue";
import { CircleHelp } from "@lucide/vue";
import { DOCS } from "#shared/docs";

const props = defineProps<{
  /** Chunks retrieved (once per turn) with no source. */
  count: number;
  /** All chunks retrieved of the filter. */
  retrieved: number;
  /** The group is not on this page: say it is on the last one. */
  listedLast?: boolean;
}>();

/** Share as a label; "< 1" rather than a misleading 0 when some retrieved chunks are unattributed. */
const pct = computed(() => {
  const share =
    props.retrieved === 0 ? 0 : (props.count / props.retrieved) * 100;
  return share > 0 && share < 1 ? "< 1" : String(Math.round(share));
});
</script>

<template>
  <p class="flex items-start gap-2 text-sm">
    <CircleHelp
      class="mt-0.5 size-4 shrink-0 text-warning"
      aria-hidden="true"
    />
    <span>
      <strong class="font-medium">Unattributed</strong>:
      <strong class="tabular-nums" data-testid="catalog-unattributed-count">{{
        count
      }}</strong>
      of
      <strong class="tabular-nums">{{ retrieved }}</strong>
      chunks retrieved ({{ pct }} %) declare no source<template
        v-if="listedLast"
        >, listed on the last page</template
      >.
      <span class="text-muted-foreground"
        >Re-ingest with ctxflow-otel ingestion to attribute them (<a
          :href="DOCS.ingestion"
          target="_blank"
          rel="noopener noreferrer"
          class="underline underline-offset-2 hover:text-primary"
          aria-label="Ingestion guide (opens in a new tab)"
          data-testid="catalog-unattributed-guide"
          >guide</a
        >).</span
      >
    </span>
  </p>
</template>
