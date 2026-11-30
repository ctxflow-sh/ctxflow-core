<script setup lang="ts">
/** Terminal-style code block with a copy button. */
import { Copy } from "@lucide/vue";
import { Button } from "@/components/ui/button";
import { copyText } from "@/lib/clipboard";

const props = defineProps<{ code: string; testid: string }>();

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
      aria-label="Copy the snippet"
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
