<script setup lang="ts">
/**
 * What shows in place of something deleted that can still be restored. It must not look live: a
 * destructive edge, its name struck through, a "Pending deletion" badge, the time left and the purge date, what is lost, and
 * two actions for who may use them: "Cancel deletion" (restore) and "Delete now" (purge at once,
 * emitted for the parent to confirm). Presentational.
 */
import { Loader2Icon, Trash2Icon } from "@lucide/vue";
import { computed } from "vue";
import PendingBadge from "@/components/app/PendingBadge.vue";
import { Button } from "@/components/ui/button";
import { formatDay } from "@/lib/format";

const props = defineProps<{
  /** Name of the target, for the accessible name of the buttons. */
  name: string;
  /** ISO 8601 time at which the purge may start. */
  purgeAfter: string;
  /** Test id of the cancel button. */
  testid: string;
  canCancel: boolean;
  busy?: boolean;
  /** Shows "Delete now" (purge before the grace period ends). */
  canPurge?: boolean;
  /** The purge is running: the badge says "Deleting now", the date goes, and the actions give way to a "Purging…" status. */
  purging?: boolean;
  /** Test id of the "Delete now" button; defaults to `testid` with `cancel-deletion` swapped. */
  purgeTestid?: string;
  /** What the purge takes with it, in a short phrase: `its data and API keys`. */
  lost?: string;
  /** Shown to who may not act; defaults to the owner-or-admin rule. */
  readonlyNote?: string;
  /** Current time in ms; defaults to the browser clock after mount (no time left before). */
  now?: number;
}>();
defineEmits<{ cancel: []; purge: [] }>();

const purgeId = computed(
  () =>
    props.purgeTestid ?? props.testid.replace("cancel-deletion", "purge-now"),
);
const locked = computed(() => props.busy || props.purging);
</script>

<template>
  <div
    class="flex flex-wrap items-center justify-between gap-x-4 gap-y-3 border-l-[3px] border-destructive py-1 pl-3.5 text-foreground"
    :aria-busy="purging"
  >
    <div class="flex min-w-0 flex-col gap-1">
      <span
        class="font-medium break-words line-through decoration-destructive/60"
        data-testid="pending-name"
        >{{ name }}</span
      >
      <PendingBadge
        :purge-after="purgeAfter"
        :now="now"
        :purging="purging"
        time-testid="pending-time-left"
      />
      <span
        v-if="purging"
        class="text-sm whitespace-normal text-muted-foreground"
        data-testid="pending-purging-note"
        >Deleted · being erased for good now<template v-if="lost"
          >; it takes {{ lost }} with it</template
        ></span
      >
      <span v-else class="text-sm whitespace-normal text-muted-foreground"
        >Deleted · purged on
        <time :datetime="purgeAfter">{{ formatDay(purgeAfter) }}</time><template
          v-if="lost"
          >; it takes {{ lost }} with it</template
        ></span
      >
    </div>

    <p
      v-if="purging"
      role="status"
      class="flex items-center gap-2 text-sm font-medium text-destructive"
      data-testid="pending-purging"
    >
      <Loader2Icon class="size-4 animate-spin" aria-hidden="true" />
      Purging…
    </p>
    <div v-else-if="canCancel || canPurge" class="flex flex-wrap gap-2">
      <Button
        v-if="canCancel"
        type="button"
        variant="outline"
        size="sm"
        :aria-label="`Cancel deletion of ${name}`"
        :disabled="locked"
        :data-testid="testid"
        @click="$emit('cancel')"
      >
        <Loader2Icon v-if="busy" class="animate-spin" aria-hidden="true" />
        Cancel deletion
      </Button>
      <Button
        v-if="canPurge"
        type="button"
        variant="destructive"
        size="sm"
        :aria-label="`Delete ${name} now, without waiting for the grace period`"
        :disabled="locked"
        :data-testid="purgeId"
        @click="$emit('purge')"
      >
        <Trash2Icon aria-hidden="true" />
        Delete now
      </Button>
    </div>
    <p
      v-else
      class="text-sm text-muted-foreground"
      data-testid="pending-readonly"
    >
      {{ readonlyNote ?? "Only an owner or an admin can restore it." }}
    </p>
  </div>
</template>
