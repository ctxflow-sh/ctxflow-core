<script setup lang="ts">
/** How others scored a turn that was just saved. Mounted only after that save. */
import { useQuery } from "@tanstack/vue-query";
import { computed } from "vue";
import ScoreMark from "@/components/scores/ScoreMark.vue";
import { useSession } from "@/composables/useSession";
import { scoreAuthor, scoreValueText } from "@/lib/scores";
import { listScoresOptions } from "@/generated/api/@tanstack/vue-query.gen";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  traceId: string;
  /** Which turn it is, as the person knows it. */
  name: string;
}>();

const session = useSession();
const scores = useQuery(
  computed(() => ({
    ...listScoresOptions({
      path: {
        projectId: props.projectId,
        environmentId: props.environmentId,
      },
      query: { traceId: props.traceId, limit: 100 },
    }),
    staleTime: 0,
  })),
);
const others = computed(() =>
  (scores.data.value?.items ?? []).filter(
    (s) => s.source !== "human" || s.author !== session.value?.user.id,
  ),
);
</script>

<template>
  <div class="min-w-0 text-sm" data-testid="queue-previous-scores">
    <p v-if="scores.isPending.value" class="text-muted-foreground">
      Reading how others scored {{ name }}…
    </p>
    <p v-else-if="scores.isError.value" class="text-destructive">
      Could not read how others scored {{ name }}.
    </p>
    <p v-else-if="others.length === 0" class="text-muted-foreground">
      Nobody else has scored {{ name }}.
    </p>
    <template v-else>
      <p class="text-muted-foreground">How others scored {{ name }}:</p>
      <ul class="flex max-h-32 flex-col gap-0.5 overflow-auto" tabindex="0">
        <li
          v-for="s in others"
          :key="s.id"
          class="flex flex-wrap items-baseline gap-x-2 break-words"
          :data-source="s.source"
          :data-field="s.field"
          data-testid="queue-previous-score"
        >
          <span class="font-medium">{{ s.field }}</span>
          <span class="tabular-nums">{{ scoreValueText(s) }}</span>
          <span class="inline-flex items-center gap-1.5 text-muted-foreground"
            ><ScoreMark :source="s.source" />{{ scoreAuthor(s) }}</span
          >
          <span v-if="s.comment" class="text-muted-foreground">{{
            s.comment
          }}</span>
        </li>
      </ul>
    </template>
  </div>
</template>
