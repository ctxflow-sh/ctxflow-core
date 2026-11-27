<script setup lang="ts">
/**
 * Text that says what unlocks something ("S10 Source reads: ...") with the mentions of S9 and
 * S10 linked to the guide. When the text names no such signal, `code` (a signal id or a lineage
 * reason code) adds a "guide" link if one exists. The text itself is never altered.
 */
import { guideHref, linkSignals } from "@/lib/docs-links";

const props = defineProps<{ text: string; code?: string | null }>();

const parts = computed(() => linkSignals(props.text));
const guide = computed(() =>
  parts.value.some((p) => p.href !== null) || !props.code
    ? null
    : guideHref(props.code),
);
</script>

<template>
  <span
    ><template v-for="(p, i) in parts" :key="i"
      ><NuxtLink
        v-if="p.href"
        :to="p.href"
        target="_blank"
        class="underline underline-offset-2 hover:text-primary"
        data-testid="doc-link"
        >{{ p.text }}</NuxtLink
      ><template v-else>{{ p.text }}</template></template
    ><template v-if="guide"
      >{{ " " }}(<NuxtLink
        :to="guide"
        target="_blank"
        class="underline underline-offset-2 hover:text-primary"
        data-testid="doc-link"
        >guide</NuxtLink
      >)</template
    ></span
  >
</template>
