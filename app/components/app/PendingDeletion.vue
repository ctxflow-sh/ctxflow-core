<script setup lang="ts">
/**
 * What shows in place of something deleted that can still be restored: the words "Deleted" and the
 * purge date, and a "Cancel deletion" button for who may use it. Presentational.
 */
import { Loader2Icon } from "@lucide/vue";
import { Button } from "@/components/ui/button";
import { formatDay } from "@/lib/format";

defineProps<{
  /** Name of the target, for the accessible name of the button. */
  name: string;
  /** ISO 8601 time at which the purge may start. */
  purgeAfter: string;
  /** Test id of the button. */
  testid: string;
  canCancel: boolean;
  busy?: boolean;
}>();
defineEmits<{ cancel: [] }>();
</script>

<template>
  <div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
    <span class="text-sm text-muted-foreground"
      >Deleted · purged on
      <time :datetime="purgeAfter">{{ formatDay(purgeAfter) }}</time></span
    >
    <Button
      v-if="canCancel"
      type="button"
      variant="outline"
      size="sm"
      :aria-label="`Cancel deletion of ${name}`"
      :disabled="busy"
      :data-testid="testid"
      @click="$emit('cancel')"
    >
      <Loader2Icon v-if="busy" class="animate-spin" aria-hidden="true" />
      Cancel deletion
    </Button>
  </div>
</template>
