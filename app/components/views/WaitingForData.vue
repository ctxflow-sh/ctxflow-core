<script setup lang="ts">
/** A key exists but no span has arrived: shows what is awaited and when to worry. */
import { RefreshCw } from "@lucide/vue";
import type { EnvironmentCapabilities } from "#shared/capabilities";
import { Button } from "@/components/ui/button";

const props = defineProps<{ caps: EnvironmentCapabilities }>();
defineEmits<{ check: [] }>();

/** The signals a first trace usually carries, in the order they show up. */
const AWAITED = ["S1", "S2", "S3", "S4"] as const;
const rows = computed(() =>
  props.caps.signals.filter((s) => AWAITED.some((a) => a === s.signal)),
);
</script>

<template>
  <section
    class="rounded-xl border border-border bg-card p-8"
    data-testid="waiting-for-data"
  >
    <div class="flex items-start gap-5">
      <span class="relative mt-1 flex size-3 shrink-0">
        <span
          class="absolute inline-flex size-full animate-ping rounded-full bg-primary opacity-60 motion-reduce:animate-none"
        />
        <span
          class="relative inline-flex size-3 rounded-full bg-primary shadow-glow"
        />
      </span>
      <div class="min-w-0">
        <h2 class="text-xl font-semibold">Waiting for the first spans</h2>
        <p class="mt-1 max-w-xl text-sm text-muted-foreground">
          The key is ready. Data lands up to a minute after a turn ends: the
          edge worker waits about 8 seconds for the last spans, then the
          normalizer builds the turn.
        </p>
      </div>
    </div>

    <ul class="mt-6 grid gap-2 sm:grid-cols-2" data-testid="waiting-signals">
      <li
        v-for="s in rows"
        :key="s.signal"
        class="flex items-center justify-between gap-3 rounded-md border border-border px-3 py-2 text-sm"
        :data-testid="`waiting-${s.signal}`"
      >
        <span class="flex items-center gap-2">
          <span class="font-mono text-xs text-muted-foreground">{{
            s.signal
          }}</span>
          {{ s.name }}
        </span>
        <span class="font-mono text-xs text-muted-foreground">{{
          s.present ? "received" : "waiting"
        }}</span>
      </li>
    </ul>

    <div class="mt-6 flex flex-wrap items-center gap-4">
      <Button variant="outline" size="sm" as-child>
        <button
          type="button"
          data-testid="waiting-check"
          @click="$emit('check')"
        >
          <RefreshCw /> Check again
        </button>
      </Button>
      <p class="text-xs text-muted-foreground">
        Still empty after a minute? Check the key, the endpoint and the
        collector log.
      </p>
    </div>
  </section>
</template>
