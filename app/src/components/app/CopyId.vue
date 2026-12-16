<script setup lang="ts">
/**
 * An id in monospace with a button that copies it to the clipboard. With `icon` only a small icon
 * button shows (for dense rows, where the id is elsewhere or too long): `testid` is then the button's
 * own test id and `label` completes its aria-label ("Copy {label}").
 */
import { Copy } from "@lucide/vue";
import { toast } from "vue-sonner";
import { Button } from "@/components/ui/button";

const props = defineProps<{
  /** The value shown and copied. */
  value: string;
  /** What the value is, for the button label (for example "environment id"). */
  label: string;
  /** Base of the `data-testid` of the value and its button (the button's own id with `icon`). */
  testid: string;
  /** Show only the icon button. */
  icon?: boolean;
}>();

async function copy(): Promise<void> {
  try {
    await navigator.clipboard.writeText(props.value);
    toast.success("Copied to the clipboard.");
  } catch {
    toast.error("Could not copy. Select the id and copy it by hand.");
  }
}
</script>

<template>
  <button
    v-if="icon"
    type="button"
    class="relative z-10 inline-flex size-6 shrink-0 items-center justify-center rounded text-muted-foreground hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
    :aria-label="`Copy ${label}`"
    :title="value"
    :data-testid="testid"
    @click="copy"
  >
    <Copy class="size-3.5" aria-hidden="true" />
  </button>
  <span v-else class="inline-flex items-center gap-1">
    <code
      class="font-mono text-[13px] text-muted-foreground"
      :data-testid="`${testid}-value`"
      >{{ value }}</code
    >
    <Button
      variant="ghost"
      size="icon"
      class="size-7"
      type="button"
      :aria-label="`Copy the ${label}`"
      :data-testid="`${testid}-copy`"
      @click="copy"
    >
      <Copy class="size-3.5" />
    </Button>
  </span>
</template>
