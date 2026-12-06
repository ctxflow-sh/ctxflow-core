<script setup lang="ts">
/**
 * An organization in its grace period: the time left, when it will be deleted, and the buttons that
 * cancel the deletion or purge it now (emitted for the parent to confirm). Nothing else of the
 * organization is open until it is restored. Presentational.
 */
import { Loader2Icon, Trash2Icon } from "@lucide/vue";
import { computed } from "vue";
import PendingBadge from "@/components/app/PendingBadge.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { formatDay } from "@/lib/format";

const props = withDefaults(
  defineProps<{
    name: string;
    /** ISO 8601 time at which the purge may start. */
    purgeAfter: string;
    busy?: boolean;
    /** An organization is restored and purged by an owner only; others read the state. */
    canCancel?: boolean;
    /** Shows "Delete now" (purge before the grace period ends). */
    canPurge?: boolean;
    /** The purge is running: the actions give way to a "Purging…" status. */
    purging?: boolean;
    /** Current time in ms; defaults to the browser clock after mount (no time left before). */
    now?: number;
  }>(),
  { canCancel: true, now: undefined },
);
defineEmits<{ cancel: []; purge: [] }>();

const locked = computed(() => props.busy || props.purging);
</script>

<template>
  <Alert
    variant="destructive"
    status="destructive"
    class="border-destructive/60 border-l-4"
    :aria-busy="purging"
    data-testid="org-pending-banner"
  >
    <AlertTitle class="line-clamp-none flex flex-col gap-2 font-medium">
      <PendingBadge
        :purge-after="purgeAfter"
        :now="now"
        :purging="purging"
        time-testid="org-time-left"
      />
      <span v-if="purging" class="text-base" data-testid="org-purging-title">
        This organization is being deleted now
      </span>
      <span v-else class="text-base">
        This organization will be deleted on
        <time :datetime="purgeAfter">{{ formatDay(purgeAfter) }}</time>
      </span>
    </AlertTitle>
    <AlertDescription class="flex flex-col gap-3">
      <p v-if="purging" class="text-foreground/80">
        <strong class="text-foreground">{{ name }}</strong> and its data are
        being erased for good. This cannot be undone.
      </p>
      <p v-else class="text-foreground/80">
        <strong class="text-foreground">{{ name }}</strong> and its data are
        erased for good on that date. Until then you can cancel the deletion;
        its other pages stay closed.
      </p>
      <p
        v-if="purging"
        role="status"
        class="flex items-center gap-2 font-medium text-destructive"
        data-testid="org-purging"
      >
        <Loader2Icon class="size-4 animate-spin" aria-hidden="true" />
        Purging…
      </p>
      <div v-else-if="canCancel" class="flex flex-col gap-2 sm:flex-row">
        <Button
          type="button"
          class="w-full sm:w-fit"
          :disabled="locked"
          data-testid="org-cancel-deletion"
          @click="$emit('cancel')"
        >
          <Loader2Icon v-if="busy" class="animate-spin" aria-hidden="true" />
          Cancel deletion
        </Button>
        <Button
          v-if="canPurge"
          type="button"
          variant="destructive"
          class="w-full sm:w-fit"
          :disabled="locked"
          data-testid="org-purge-now"
          @click="$emit('purge')"
        >
          <Trash2Icon aria-hidden="true" />
          Delete now
        </Button>
      </div>
      <p v-else class="text-foreground/80" data-testid="org-pending-readonly">
        Only an owner can restore the organization or delete it now.
      </p>
    </AlertDescription>
  </Alert>
</template>
