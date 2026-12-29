<script setup lang="ts">
/** The stored value a text of an answer was taken from, read when it is opened. */
import { computed } from "vue";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { useWholeText } from "@/composables/useWholeText";
import { prettyValue, textReason, truncatedNote } from "@/lib/turn-text";

const props = defineProps<{
  turnRef: string;
  name: "question" | "answer" | "thinking";
  storeText: boolean;
  retentionDays: number;
}>();

const LABELS = {
  question: "Question",
  answer: "Answer",
  thinking: "Thinking",
} as const;

const { query, whole } = useWholeText(() => props.turnRef, true);
const value = computed(() =>
  props.name === "question" ? whole.value?.prompt : whole.value?.[props.name],
);
const shown = computed(() => {
  const text = value.value;
  if (text === undefined) return "";
  if (text.text !== null) return prettyValue(text.text);
  return textReason(text, props.storeText, props.retentionDays) ?? "No text";
});
</script>

<template>
  <div class="flex min-w-0 flex-col gap-3" data-testid="chat-opened-original">
    <p class="text-xs text-muted-foreground">Original, as it is stored</p>
    <h2 class="text-sm font-semibold">{{ LABELS[name] }}</h2>
    <p
      v-if="query.isError.value"
      role="alert"
      class="flex flex-wrap items-center gap-2 text-sm text-destructive"
    >
      Could not load it.
      <Button variant="outline" size="sm" @click="void query.refetch()"
        >Try again</Button
      >
    </p>
    <Skeleton v-else-if="value === undefined" class="h-32 w-full" />
    <template v-else>
      <pre
        class="max-h-[60dvh] overflow-auto rounded-md border border-border bg-background p-2.5 font-mono text-xs break-words whitespace-pre-wrap"
        tabindex="0"
        :aria-label="`Original ${LABELS[name].toLowerCase()}`"
        >{{ shown }}</pre>
      <p
        v-if="truncatedNote(value)"
        class="text-xs text-muted-foreground"
        data-testid="text-truncated"
      >
        {{ truncatedNote(value) }}
      </p>
    </template>
  </div>
</template>
