<script setup lang="ts">
/** A new key's secret, shown once: the value in mono, one copy button and one warning line. */
import { Copy } from "@lucide/vue";
import { Button } from "@/components/ui/button";
import { copyText } from "@/lib/clipboard";

const props = defineProps<{
  secret: string;
  /** `data-testid` of the value and of the copy button. */
  testid: string;
  copyTestid: string;
  /** Accessible name of the copy button. */
  label?: string;
}>();

function copy(): Promise<void> {
  return copyText(props.secret, {
    failed: "Could not copy. Select the key and copy it by hand.",
  });
}
</script>

<template>
  <div class="flex flex-col gap-1.5" data-testid="secret-once">
    <div
      class="flex items-center gap-2 rounded-md border border-border bg-muted/40 py-1.5 pr-1.5 pl-3"
    >
      <code
        class="min-w-0 flex-1 font-mono text-[13px] break-all"
        :data-testid="testid"
        >{{ secret }}</code
      >
      <Button
        size="sm"
        :aria-label="label ?? 'Copy the API key'"
        :data-testid="copyTestid"
        @click="copy"
        ><Copy />Copy</Button
      >
    </div>
    <p class="text-xs text-warning">Shown once. Store it now.</p>
  </div>
</template>
