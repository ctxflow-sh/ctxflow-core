<script setup lang="ts">
/** Two-factor backup codes, shown once: mono grid, copy, download and one warning line. */
import { Copy, Download } from "@lucide/vue";
import { toast } from "vue-sonner";
import { Button } from "@/components/ui/button";

const props = defineProps<{ codes: string[] }>();
const emit = defineEmits<{ download: [] }>();

async function copy(): Promise<void> {
  try {
    await navigator.clipboard.writeText(props.codes.join("\n"));
    toast.success("Copied to the clipboard.");
  } catch {
    toast.error("Could not copy. Select the codes and copy them by hand.");
  }
}
</script>

<template>
  <div class="flex flex-col gap-2" data-testid="backup-codes">
    <ul
      class="grid grid-cols-2 gap-x-6 gap-y-1.5 rounded-md border border-border bg-muted/40 p-3 font-mono text-[13px] tabular-nums"
    >
      <li v-for="c in codes" :key="c" data-testid="backup-code">{{ c }}</li>
    </ul>
    <div class="flex flex-wrap items-center gap-2">
      <Button size="sm" data-testid="backup-copy" @click="copy"
        ><Copy />Copy</Button
      >
      <Button
        size="sm"
        variant="outline"
        data-testid="backup-download"
        @click="emit('download')"
        ><Download />Download .txt</Button
      >
      <p class="text-xs text-warning">Shown once. Each code works one time.</p>
    </div>
  </div>
</template>
