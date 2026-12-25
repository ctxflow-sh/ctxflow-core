<script setup lang="ts">
/**
 * The prompts the model calls of a turn used. A name links to its prompt; a name the project has no prompt for
 * (an app may write any) is plain text.
 */
import { computed } from "vue";
import { RouterLink, useRoute } from "vue-router";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { useProjectPrompts } from "@/composables/usePromptLists";
import type { AnalyticsPromptUse as PromptUse } from "@/generated/api/types.gen";

const props = defineProps<{ prompts: PromptUse[] }>();

const pathOf = useEnvPathOf();
const { data } = useProjectPrompts(String(useRoute().params.id));
const rows = computed(() =>
  props.prompts.map((use) => {
    const id = data.value?.find((p) => p.name === use.name)?.id;
    return {
      ...use,
      to: id === undefined ? null : pathOf(`prompts/${encodeURIComponent(id)}`),
      /** The list is read and has no such name. */
      unknown: data.value !== undefined && id === undefined,
    };
  }),
);
</script>

<template>
  <ul
    class="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1 text-sm"
    aria-label="Prompts of this turn"
    data-testid="turn-prompts"
  >
    <li
      v-for="p in rows"
      :key="`${p.name} ${p.version}`"
      class="min-w-0 [overflow-wrap:anywhere]"
      data-testid="turn-prompt"
      :data-prompt="p.name"
    >
      <span class="text-muted-foreground">Prompt </span>
      <RouterLink
        v-if="p.to !== null"
        :to="p.to"
        class="rounded-sm text-primary underline-offset-2 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50"
        data-testid="turn-prompt-link"
        >{{ p.name }}</RouterLink
      >
      <span v-else>{{ p.name }}</span>
      <span class="text-muted-foreground tabular-nums">
        · {{ p.version === null ? "fallback text" : `v${p.version}` }}</span
      >
      <span v-if="p.unknown" class="text-muted-foreground">
        (not in this project)</span
      >
    </li>
  </ul>
</template>
