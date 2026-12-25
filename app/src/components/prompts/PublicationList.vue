<script setup lang="ts">
/** What was published in the environment, newest first: the first entry is live. */
import ListStates from "@/components/prompts/ListStates.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import { Badge } from "@/components/ui/badge";
import type { CursorList } from "@/composables/useCursorList";
import { usePersonName } from "@/composables/usePersonName";
import { formatDateTime } from "@/lib/format";
import { variantsText } from "@/lib/prompts";
import type { PromptsRolloutBody as Rollout } from "@/generated/api/types.gen";

defineProps<{ rollouts: CursorList<Rollout>; environment: string }>();

const person = usePersonName();
</script>

<template>
  <section
    :aria-label="`Published in ${environment}`"
    data-testid="prompt-publications"
  >
    <PanelHeader :title="`Published in ${environment}`" />
    <ListStates
      v-bind="{
        loading: rollouts.loading.value,
        failed: rollouts.failed.value,
        count: rollouts.items.value.length,
        hasMore: rollouts.hasMore.value,
        loadingMore: rollouts.loadingMore.value,
      }"
      what="the publications"
      :empty="`Nothing published in ${environment} yet.`"
      more="Load older publications"
      testid="prompt-publications"
      @retry="rollouts.retry()"
      @more="rollouts.fetchMore()"
    >
      <ul class="divide-y divide-border border-b border-border">
        <li
          v-for="(r, index) in rollouts.items.value"
          :key="r.id"
          class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 px-4 py-2.5 text-sm"
          data-testid="prompt-publication-row"
        >
          <span class="min-w-0 [overflow-wrap:anywhere]"
            >{{ formatDateTime(r.createdAt) }}, {{ person(r.createdBy) }}:
            {{ variantsText(r.variants)
            }}<template v-if="r.variants.length === 1"> 100%</template></span
          >
          <Badge v-if="index === 0" variant="soft">Live</Badge>
        </li>
      </ul>
    </ListStates>
  </section>
</template>
