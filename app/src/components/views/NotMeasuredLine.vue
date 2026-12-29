<script setup lang="ts">
/** The folded line of Overview that names the figures of Health the environment does not send data for. */
import Pulse from "@/components/views/Pulse.vue";
import { SIGNAL_CATALOG } from "#shared/capabilities";
import type { AnalyticsHealthBody as Health } from "@/generated/api/types.gen";
import type { BlockRead } from "@/lib/overview";

defineProps<{ health: BlockRead<Health> }>();
</script>

<template>
  <p v-if="!health.data && !health.failed" class="px-4 py-2 text-[13px]">
    <Pulse class="w-56" />
  </p>
  <details
    v-else-if="health.data && health.data.notMeasured.length > 0"
    class="group px-4 py-2 text-[13px]"
    data-testid="not-measured"
  >
    <summary
      class="flex cursor-pointer list-none flex-wrap items-center gap-1.5 text-muted-foreground"
    >
      <span
        class="size-2 rounded-full bg-muted-foreground/60"
        aria-hidden="true"
      />
      Not measured:
      {{ health.data.notMeasured.map((n) => n.label).join(", ") }}
      <span class="text-primary">— how to enable</span>
    </summary>
    <p class="mt-2 pl-3.5 text-muted-foreground">
      Each figure needs data your environment does not send yet.
    </p>
    <ul class="mt-1 flex flex-col gap-1 pl-3.5">
      <li
        v-for="n in health.data.notMeasured"
        :key="n.figure"
        :data-testid="`not-measured-${n.figure}`"
      >
        {{ n.label }}:
        <a
          v-if="n.docsPath"
          :href="n.docsPath"
          target="_blank"
          rel="noopener noreferrer"
          class="text-primary underline-offset-2 hover:underline"
          >{{ SIGNAL_CATALOG[n.signal].name }} guide</a
        >
        <span v-else class="text-muted-foreground">{{
          SIGNAL_CATALOG[n.signal].name
        }}</span>
      </li>
    </ul>
  </details>
</template>
