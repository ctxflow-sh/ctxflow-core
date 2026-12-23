<script setup lang="ts">
/**
 * What a filtered list shows while it has nothing yet and there is more to search: that it is searching,
 * with a way to stop; stopped or failed, with a way to go on.
 */
import { Loader2Icon } from "@lucide/vue";
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import { Button } from "@/components/ui/button";

defineProps<{
  searching: boolean;
  failed: boolean;
  /** What the rows are, e.g. "traces". */
  noun: string;
}>();
defineEmits<{ stop: []; resume: [] }>();
</script>

<template>
  <PanelEmpty
    class="flex flex-col items-center gap-3 px-6 py-10 text-center"
    data-testid="search-older"
    :data-state="searching ? 'searching' : failed ? 'failed' : 'stopped'"
  >
    <p role="status" class="flex items-center gap-2 text-foreground">
      <Loader2Icon
        v-if="searching"
        class="size-4 animate-spin motion-reduce:animate-none"
        aria-hidden="true"
      />
      {{
        searching
          ? `Searching older ${noun}…`
          : failed
            ? `The search of older ${noun} failed.`
            : `Search stopped. Older ${noun} were not searched yet.`
      }}
    </p>
    <Button
      size="sm"
      variant="outline"
      :data-testid="searching ? 'search-stop' : 'search-resume'"
      @click="searching ? $emit('stop') : $emit('resume')"
      >{{ searching ? "Stop" : "Load more" }}</Button
    >
  </PanelEmpty>
</template>
