<script setup lang="ts">
/** The code of the charts did not load: a new load of the page asks for it again. */
import { RefreshCw } from "@lucide/vue";
import { Button } from "@/components/ui/button";

defineOptions({ inheritAttrs: false });

function reload(): void {
  window.location.reload();
}
</script>

<template>
  <div
    class="flex flex-col items-center gap-3 py-6 text-center"
    role="alert"
    data-testid="chart-load-error"
  >
    <p class="text-sm text-destructive">Could not load the chart.</p>
    <Button variant="outline" size="sm" @click="reload">
      <RefreshCw /> Try again
    </Button>
  </div>
</template>
