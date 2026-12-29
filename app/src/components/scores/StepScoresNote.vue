<script setup lang="ts">
/** Scores of steps and items inside the answers: no figure of the tab counts them, so it says where they are. */
import { RouterLink, type RouteLocationRaw } from "vue-router";
import { countOf } from "@/lib/format";

defineProps<{
  count: number;
  /** The Chat tab on the first answer that has one. */
  to: RouteLocationRaw;
}>();
</script>

<template>
  <p data-testid="scores-steps">
    {{ countOf(count, "score") }} of a step or item inside an answer
    {{ count === 1 ? "is" : "are" }} not counted here.
    <RouterLink
      :to="to"
      class="rounded-sm text-primary underline underline-offset-4 outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
      data-testid="scores-steps-link"
      >Open the first such answer in the Chat</RouterLink
    >
    and see "All scores and history".
  </p>
</template>
