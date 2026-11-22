<script setup lang="ts">
/** Terminal-style code block with a copy button. */
import { Copy } from "@lucide/vue";
import { toast } from "vue-sonner";
import { Button } from "@/components/ui/button";

const props = defineProps<{ code: string; testid: string }>();

/** Copies the code to the clipboard. */
async function copy(): Promise<void> {
  try {
    await navigator.clipboard.writeText(props.code);
    toast.success("Copied to the clipboard.");
  } catch {
    toast.error("Could not copy. Select the text and copy it by hand.");
  }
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
