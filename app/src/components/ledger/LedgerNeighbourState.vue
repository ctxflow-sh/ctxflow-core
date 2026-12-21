<script setup lang="ts">
/** What the search for the neighbour of the open event is doing, under its link: looking, found none, or failed. */
defineProps<{
  status: "loading" | "missing" | "error";
  /** "older" or "newer". */
  which: string;
}>();
defineEmits<{ retry: [] }>();
</script>

<template>
  <p
    :class="[
      'mt-0.5 text-xs',
      status === 'loading' ? 'text-muted-foreground' : 'text-destructive',
    ]"
    role="status"
    data-testid="ledger-neighbour-state"
    :data-state="status"
  >
    <template v-if="status === 'loading'">Looking for the event…</template>
    <template v-else-if="status === 'missing'"
      >No {{ which }} event can be read.</template
    >
    <template v-else
      >The lookup failed.
      <button
        type="button"
        class="underline"
        data-testid="ledger-neighbour-retry"
        @click="$emit('retry')"
      >
        Retry
      </button></template
    >
  </p>
</template>
