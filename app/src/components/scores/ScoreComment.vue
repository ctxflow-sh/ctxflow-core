<script setup lang="ts">
/**
 * What the author of a score wrote about it (the reason, for a judge): quiet, with its line breaks. A long one
 * folds after some lines.
 */
import { useResizeObserver } from "@vueuse/core";
import { ref, useId, useTemplateRef } from "vue";
import { Button } from "@/components/ui/button";

defineProps<{ text: string }>();

const id = useId();
const open = ref(false);
/** The fold hides a part of the text. */
const cut = ref(false);
const body = useTemplateRef("body");
useResizeObserver(body, () => {
  const element = body.value;
  if (element !== null && !open.value)
    cut.value = element.scrollHeight > element.clientHeight + 1;
});
</script>

<template>
  <span class="flex flex-col items-start text-muted-foreground">
    <span
      :id="id"
      ref="body"
      :class="[
        'max-w-full wrap-anywhere whitespace-pre-wrap',
        !open && 'line-clamp-4',
      ]"
      data-testid="score-comment"
      >{{ text }}</span
    >
    <!-- Above the link that covers a row of an answer. -->
    <Button
      v-if="cut"
      variant="link"
      size="sm"
      class="relative z-10 h-auto p-0 text-xs"
      :aria-expanded="open"
      :aria-controls="id"
      data-testid="score-comment-toggle"
      @click="open = !open"
      >{{ open ? "Show less" : "Show all" }}</Button
    >
  </span>
</template>
