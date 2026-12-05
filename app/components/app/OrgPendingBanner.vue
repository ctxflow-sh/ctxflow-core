<script setup lang="ts">
/**
 * An organization in its grace period: when it will be deleted and the button that cancels it.
 * Nothing else of the organization is open until it is restored. Presentational.
 */
import { Loader2Icon } from "@lucide/vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { formatDay } from "@/lib/format";

defineProps<{
  name: string;
  /** ISO 8601 time at which the purge may start. */
  purgeAfter: string;
  busy?: boolean;
}>();
defineEmits<{ cancel: [] }>();
</script>

<template>
  <Alert status="warning" data-testid="org-pending-banner">
    <AlertTitle class="font-medium">
      This organization will be deleted on
      <time :datetime="purgeAfter">{{ formatDay(purgeAfter) }}</time>
    </AlertTitle>
    <AlertDescription class="flex flex-col gap-3">
      <p>
        <strong>{{ name }}</strong> and its data are erased for good on that
        date. Until then you can cancel the deletion; its other pages stay
        closed.
      </p>
      <Button
        type="button"
        class="w-full sm:w-fit"
        :disabled="busy"
        data-testid="org-cancel-deletion"
        @click="$emit('cancel')"
      >
        <Loader2Icon v-if="busy" class="animate-spin" aria-hidden="true" />
        Cancel deletion
      </Button>
    </AlertDescription>
  </Alert>
</template>
