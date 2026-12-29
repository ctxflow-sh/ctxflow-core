<script setup lang="ts">
/** A request of a view failed: says so and offers a retry, instead of a blank view. */
import { RefreshCw } from "@lucide/vue";
import { Button } from "@/components/ui/button";

defineProps<{
  /** What could not be loaded, e.g. "the conversations". */
  what: string;
  /** Inside a panel: no frame and less air. */
  compact?: boolean;
  /** Another block of the same failed read announces it: this one shows it without an alert. */
  quiet?: boolean;
}>();
defineEmits<{ retry: [] }>();
</script>

<template>
  <div
    class="flex flex-col items-center justify-center gap-3 text-center"
    :class="
      compact
        ? 'px-4 py-4'
        : 'rounded-lg border border-dashed border-destructive/50 p-10'
    "
    data-testid="view-error"
    :role="quiet ? undefined : 'alert'"
  >
    <p class="text-sm text-destructive">Could not load {{ what }}.</p>
    <Button
      variant="outline"
      size="sm"
      data-testid="view-error-retry"
      @click="$emit('retry')"
    >
      <RefreshCw /> Try again
    </Button>
  </div>
</template>
