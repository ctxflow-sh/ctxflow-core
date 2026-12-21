<script setup lang="ts">
/** An icon button that copies `value`; its icon shows the success colour for a moment after it copied (no toast). */
import { Check, Copy } from "@lucide/vue";
import { onScopeDispose, ref } from "vue";
import { toast } from "vue-sonner";

const props = defineProps<{
  /** The text to copy. */
  value: string;
  /** What it is, for the button ("hash", "payload"). */
  label: string;
  testid: string;
}>();

/** How long the button shows it copied. */
const DONE_MS = 1200;
const done = ref(false);
let timer: ReturnType<typeof setTimeout> | undefined;
async function copy(): Promise<void> {
  try {
    await navigator.clipboard.writeText(props.value);
  } catch {
    toast.error("Could not copy. Select the text and copy it by hand.");
    return;
  }
  done.value = true;
  clearTimeout(timer);
  timer = setTimeout(() => (done.value = false), DONE_MS);
}
onScopeDispose(() => clearTimeout(timer));
</script>

<template>
  <button
    type="button"
    :class="[
      'inline-flex size-6 shrink-0 items-center justify-center rounded-md outline-none hover:bg-accent focus-visible:ring-[3px] focus-visible:ring-ring/50',
      done ? 'text-success' : 'text-muted-foreground hover:text-foreground',
    ]"
    :aria-label="`Copy ${label}`"
    :title="`Copy ${label}`"
    :data-testid="testid"
    :data-done="done ? 'true' : undefined"
    @click="copy"
  >
    <Check v-if="done" class="size-3.5" aria-hidden="true" />
    <Copy v-else class="size-3.5" aria-hidden="true" />
  </button>
</template>
