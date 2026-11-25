<script setup lang="ts">
/**
 * Waiting for the first data: one line, the four first signals as dots, and the how-to behind an
 * (i). Replaces the 3-sentence block and the S-codes of `WaitingForData` everywhere it repeats.
 */
import { BookOpen } from "@lucide/vue";
import type { EnvironmentCapabilities } from "#shared/capabilities";
import CopyId from "@/components/app/CopyId.vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import { ENDPOINT } from "@/design/ux-p3";
import { DOCS_HREF } from "@/lib/otlp";

const props = defineProps<{ caps: EnvironmentCapabilities }>();

const FIRST = ["S1", "S2", "S3", "S4"] as const;
const rows = computed(() =>
  props.caps.signals.filter((s) => FIRST.some((f) => f === s.signal)),
);
</script>

<template>
  <section
    class="rounded-lg border border-dashed border-border bg-card px-4 py-4 sm:px-5"
    data-testid="waiting-line"
  >
    <p class="flex items-center gap-2.5 text-base font-medium">
      <span class="relative flex size-2.5" aria-hidden="true">
        <span
          class="absolute inline-flex size-full animate-ping rounded-full bg-muted-foreground/60 motion-reduce:animate-none"
        />
        <span class="relative size-2.5 rounded-full bg-muted-foreground" />
      </span>
      Waiting for the first trace
      <InfoPopover label="waiting for data" testid="waiting-info">
        <p class="flex flex-wrap items-center gap-1">
          Send to
          <CopyId
            :value="ENDPOINT"
            label="endpoint"
            testid="waiting-endpoint"
          />
          with the key as a Bearer token.
        </p>
        <p>
          Data shows up to a minute after a turn ends; this page refreshes by
          itself.
        </p>
        <p class="text-muted-foreground">
          Still empty? Look for 401 in the collector log.
        </p>
        <a
          :href="DOCS_HREF"
          class="inline-flex items-center gap-1 text-primary underline underline-offset-2"
          ><BookOpen class="size-3.5" aria-hidden="true" />guide</a
        >
      </InfoPopover>
    </p>
    <ul
      class="mt-3 flex flex-wrap gap-x-5 gap-y-1.5 text-sm"
      data-testid="waiting-signals"
    >
      <li
        v-for="s in rows"
        :key="s.signal"
        class="inline-flex items-center gap-1.5"
        :data-present="s.present"
      >
        <span
          :class="[
            'size-2 rounded-full',
            s.present ? 'bg-success' : 'border-2 border-muted-foreground/60',
          ]"
          aria-hidden="true"
        />
        <span :class="s.present ? '' : 'text-muted-foreground'">{{
          s.name
        }}</span>
        <span class="sr-only">{{ s.present ? "received" : "waiting" }}</span>
      </li>
    </ul>
  </section>
</template>
