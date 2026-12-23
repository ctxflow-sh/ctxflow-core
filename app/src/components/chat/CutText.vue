<script setup lang="ts">
/** Under a text the chat cut: offers the whole one. */
import { Button } from "@/components/ui/button";

defineProps<{
  /** The whole text was asked for and is not here yet. */
  loading: boolean;
  failed: boolean;
}>();
defineEmits<{ whole: [] }>();
</script>

<template>
  <p class="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
    Cut here.
    <Button
      variant="link"
      size="sm"
      class="h-auto p-0 text-xs"
      :disabled="loading"
      data-testid="chat-whole-text"
      @click="$emit('whole')"
      >{{ loading ? "Loading…" : "Show the whole text" }}</Button
    >
    <span v-if="failed" role="alert" class="text-destructive"
      >Could not load it.</span
    >
  </p>
</template>
