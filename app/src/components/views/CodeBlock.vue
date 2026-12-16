<script setup lang="ts">
/** Terminal-style code block with a copy button. */
import { Copy } from "@lucide/vue";
import { Button } from "@/components/ui/button";
import { copyText } from "@/lib/clipboard";

const props = withDefaults(
  defineProps<{
    code: string;
    testid: string;
    /** Accessible name of the copy button; unique per block when a page holds several. */
    label?: string;
  }>(),
  { label: "Copy the snippet" },
);

/** Copies the code to the clipboard. */
function copy(): Promise<void> {
  return copyText(props.code);
}
</script>

<template>
  <div class="surface-terminal">
    <div class="flex justify-end px-2 pt-2">
      <Button
        variant="ghost"
        size="icon-xs"
        type="button"
        :aria-label="label"
        :data-testid="`${testid}-copy`"
        @click="copy"
      >
        <Copy />
      </Button>
    </div>
    <pre
      class="overflow-x-auto px-4 pt-1 pb-4 text-[12.5px] leading-relaxed"
      :data-testid="testid"
      >{{ code }}</pre>
  </div>
</template>
