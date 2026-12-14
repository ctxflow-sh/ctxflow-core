<script setup lang="ts">
/** Terminal-style code block with a copy button. */
import { withDefaults } from "vue";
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
  <div class="surface-terminal relative">
    <Button
      variant="ghost"
      size="icon-xs"
      class="absolute top-2 right-2"
      type="button"
      :aria-label="label"
      :data-testid="`${testid}-copy`"
      @click="copy"
    >
      <Copy />
    </Button>
    <pre
      class="overflow-x-auto p-4 pr-10 text-[12.5px] leading-relaxed"
      :data-testid="testid"
      >{{ code }}</pre>
  </div>
</template>
