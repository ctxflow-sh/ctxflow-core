<script setup lang="ts">
/**
 * Text that says what unlocks something ("Source reads: ...") with the mentions of index writes and
 * source reads linked to the guide. When the text names no such signal, `code` (a signal id or a lineage
 * reason code) adds a "guide" link if one exists.
 */

import { computed } from "vue";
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
      ><a
        v-if="p.href"
        :href="p.href"
        target="_blank"
        rel="noopener noreferrer"
        class="underline underline-offset-2 hover:text-primary"
        data-testid="doc-link"
        >{{ p.text }}</a
      ><template v-else>{{ p.text }}</template></template
    ><template v-if="guide"
      >{{ " " }}(<a
        :href="guide"
        target="_blank"
        rel="noopener noreferrer"
        class="underline underline-offset-2 hover:text-primary"
        data-testid="doc-link"
        >guide</a
      >)</template
    ></span
  >
</template>
