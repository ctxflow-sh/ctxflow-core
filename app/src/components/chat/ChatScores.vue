<script setup lang="ts">
/** One part of the panel: the person's form for a target and, closed, every score of it with its history. */
import { ref } from "vue";
import AnnotationForm from "@/components/scores/AnnotationForm.vue";
import TraceScores from "@/components/scores/TraceScores.vue";
import { targetKey, type ScoreTarget } from "@/lib/annotation";

defineProps<{
  projectId: string;
  environmentId: string;
  target: ScoreTarget;
  /** The trace as `getTrace` names it, to name scored spans. */
  traceRef?: string;
  title: string;
  submitLabel: string;
  nextLabel?: string;
  lastHint?: string;
  /** The person can annotate this target here. */
  form: boolean;
  /** Why nothing can be saved now. */
  blocked?: string;
  fieldIds?: readonly string[];
  /** Every score of the target, of anyone, can be opened. */
  scores: boolean;
}>();
defineEmits<{ saved: [] }>();

const annotation = ref<InstanceType<typeof AnnotationForm> | null>(null);
defineExpose({
  pressSave: () => {
    annotation.value?.pressSave();
  },
});

const open = ref(false);
function toggled(event: Event): void {
  if (event.target instanceof HTMLDetailsElement)
    open.value = event.target.open;
}
</script>

<template>
  <div class="flex min-w-0 flex-col gap-3">
    <AnnotationForm
      v-if="form"
      ref="annotation"
      :key="targetKey(target)"
      :project-id="projectId"
      :environment-id="environmentId"
      :target="target"
      :title="title"
      :submit-label="submitLabel"
      :next-label="nextLabel"
      :last-hint="lastHint"
      :blocked="blocked"
      :field-ids="fieldIds"
      @saved="$emit('saved')"
    />
    <h3 v-else class="text-sm font-semibold">{{ title }}</h3>
    <details
      v-if="scores"
      :key="targetKey(target)"
      data-testid="chat-all-scores"
      @toggle="toggled"
    >
      <summary
        class="w-fit cursor-pointer rounded-sm text-sm text-muted-foreground outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
        data-testid="chat-all-scores-toggle"
      >
        All scores and history
      </summary>
      <TraceScores
        v-if="open"
        v-bind="target"
        :trace-ref="traceRef"
        :project-id="projectId"
        :environment-id="environmentId"
      />
    </details>
  </div>
</template>
