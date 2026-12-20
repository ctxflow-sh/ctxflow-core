<script setup lang="ts">
/** Newer / older controls for keyset (cursor) pagination: the API has no page numbers or totals. */
import { useAfterDelay } from "@/composables/useAfterDelay";
import { ref, watch, withDefaults } from "vue";
import { ChevronLeft, ChevronRight, Loader2Icon } from "@lucide/vue";
import { Button } from "@/components/ui/button";

const props = withDefaults(
  defineProps<{
    /** Rows on this page. */
    shown: number;
    hasNewer: boolean;
    hasOlder: boolean;
    /** What the rows are, e.g. "conversations". */
    noun: string;
    /** How the rows are ordered. */
    order?: string;
    /** A page is on its way: both buttons wait, the one pressed shows a spinner. */
    busy?: boolean;
    /** Fixed at the bottom of a panel: top border, sidebar background and compact padding. */
    docked?: boolean;
    /** `data-testid` of the Newer and Older buttons. */
    newerTestid?: string;
    olderTestid?: string;
  }>(),
  {
    order: "newest first",
    busy: false,
    docked: false,
    newerTestid: "pagination-newer",
    olderTestid: "pagination-older",
  },
);
defineEmits<{ newer: []; older: [] }>();
/** A wait that starts this soon after a press is the press's. */
const PRESS_WINDOW_MS = 1000;
/** The button the user pressed last, and when: the one that shows the spinner. */
const pressed = ref<"newer" | "older" | null>(null);
let pressedAt = 0;
function press(which: "newer" | "older"): void {
  pressed.value = which;
  pressedAt = Date.now();
}
/** The spinner waits like every loading part: a quick page shows none. */
const spinning = useAfterDelay(() => props.busy);
watch(
  () => props.busy,
  (on) => {
    // A wait that did not start by this press (a range change) is not the button's.
    if (!on || Date.now() - pressedAt > PRESS_WINDOW_MS) pressed.value = null;
  },
);
</script>

<template>
  <div
    :aria-busy="busy"
    :class="[
      'flex items-center justify-between text-sm text-muted-foreground',
      docked ? 'shrink-0 border-t border-border bg-sidebar px-3 py-2' : 'pt-3',
    ]"
    data-testid="pagination"
  >
    <span data-testid="pagination-count"
      >{{ shown }} {{ noun }} · {{ order }}</span
    >
    <div class="flex gap-2">
      <Button
        variant="outline"
        size="sm"
        :disabled="!hasNewer || busy"
        :data-testid="newerTestid"
        @click="
          press('newer');
          $emit('newer');
        "
      >
        <Loader2Icon
          v-if="spinning && pressed === 'newer'"
          class="animate-spin motion-reduce:animate-none"
          aria-hidden="true"
          data-testid="pagination-busy"
        />
        <ChevronLeft v-else /> Newer
      </Button>
      <Button
        variant="outline"
        size="sm"
        :disabled="!hasOlder || busy"
        :data-testid="olderTestid"
        @click="
          press('older');
          $emit('older');
        "
      >
        Older
        <Loader2Icon
          v-if="spinning && pressed === 'older'"
          class="animate-spin motion-reduce:animate-none"
          aria-hidden="true"
          data-testid="pagination-busy"
        />
        <ChevronRight v-else />
      </Button>
    </div>
  </div>
</template>
