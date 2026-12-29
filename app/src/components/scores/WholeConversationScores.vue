<script setup lang="ts">
/** The scores of the conversation itself. Nothing is shown when it has none. */
import { computed } from "vue";
import ScoreByAuthor from "@/components/scores/ScoreByAuthor.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Button } from "@/components/ui/button";
import type { ConversationScoreRows } from "@/composables/useConversationScoreRows";
import { byField } from "@/lib/score-groups";

const props = defineProps<{ whole: ConversationScoreRows }>();
const fields = computed(() => byField(props.whole.rows.value));
</script>

<template>
  <ViewError
    v-if="whole.failed.value && fields.length === 0"
    what="the scores of the whole conversation"
    @retry="whole.retry()"
  />
  <section
    v-else-if="fields.length > 0"
    aria-labelledby="scores-whole"
    data-testid="scores-whole"
  >
    <h2 id="scores-whole" class="mb-2 text-[15px] font-semibold">
      Whole conversation
    </h2>
    <dl class="flex flex-col gap-1.5 text-sm">
      <div
        v-for="f in fields"
        :key="f.id"
        class="grid grid-cols-[7rem_minmax(0,1fr)] gap-x-3 lg:grid-cols-[11rem_minmax(0,1fr)]"
        data-testid="scores-whole-field"
        :data-field="f.name"
      >
        <dt class="wrap-anywhere text-muted-foreground">{{ f.name }}</dt>
        <dd><ScoreByAuthor :scores="f.scores" /></dd>
      </div>
    </dl>
    <Button
      v-if="whole.more.value"
      variant="outline"
      size="sm"
      class="mt-2"
      data-testid="scores-whole-more"
      @click="whole.fetchMore()"
      >Show more scores</Button
    >
  </section>
</template>
