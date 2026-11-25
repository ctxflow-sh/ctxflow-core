<script setup lang="ts">
/** A new key's secret, shown once: the value in mono, one copy button and one warning line. */
import { Copy } from "@lucide/vue";
import { Button } from "@/components/ui/button";

defineProps<{ secret: string }>();
</script>

<template>
  <div class="flex flex-col gap-1.5" data-testid="secret-once">
    <div
      class="flex items-center gap-2 rounded-md border border-border bg-muted/40 py-1.5 pr-1.5 pl-3"
    >
      <code
        class="min-w-0 flex-1 font-mono text-[13px] break-all"
        data-testid="secret-value"
        >{{ secret }}</code
      >
      <Button size="sm" data-testid="secret-copy"><Copy />Copy</Button>
    </div>
    <p class="text-xs text-warning">Shown once. Store it now.</p>
  </div>
</template>
