<script setup lang="ts">
/** Typed text that cannot be saved from this screen: readable, and copied in one step. */
import { useClipboard } from "@vueuse/core";
import { Button } from "@/components/ui/button";

const props = defineProps<{
  text: string;
  /** It was written on a conversation the person has left. */
  left: boolean;
}>();

const { copy, copied, isSupported } = useClipboard({ legacy: true });
</script>

<template>
  <section
    class="flex max-h-56 shrink-0 flex-col gap-1.5 border-b border-border px-4 py-2 text-sm"
    aria-label="Text that is not saved"
    data-testid="queue-kept-text"
  >
    <p class="text-warning">
      Not saved. It stays while this page is open.<template v-if="left">
        The conversation you wrote it on is free again for others.</template
      >
    </p>
    <textarea
      readonly
      class="min-h-20 w-full rounded-md border border-border bg-card p-2 font-mono text-xs outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
      aria-label="What you wrote and did not save"
      :rows="Math.min(8, props.text.split('\n').length)"
      :value="text"
    />
    <Button
      v-if="isSupported"
      variant="outline"
      size="sm"
      class="w-fit"
      data-testid="queue-kept-copy"
      @click="copy(props.text)"
      >{{ copied ? "Copied" : "Copy" }}</Button
    >
  </section>
</template>
