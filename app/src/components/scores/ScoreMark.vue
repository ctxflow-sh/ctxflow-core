<script setup lang="ts">
/** The mark of a source of scores. The shape tells the source, not the color. Decorative: name the source in text. */
import type { ScoreSource } from "@/lib/scores";

const SHAPES: Record<ScoreSource, string> = {
  human: "rounded-full",
  judge: "",
  end_user: "[clip-path:polygon(50%_0,100%_100%,0_100%)]",
  api: "rotate-45 scale-[0.8]",
};
defineProps<{ source: ScoreSource }>();
</script>

<template>
  <span
    aria-hidden="true"
    :class="['inline-block size-3 shrink-0 bg-foreground', SHAPES[source]]"
    :data-source="source"
  />
</template>
