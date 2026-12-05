<script setup lang="ts">
/** Empty state for a 403 `feature_not_licensed`. Generic: it takes the feature name. */
import { Lock } from "@lucide/vue";
import { Button } from "@/components/ui/button";
import type { LicenseFeature } from "@/lib/license-view";

defineProps<{
  /** The feature: display label and internal name. */
  feature: LicenseFeature;
  /** Whether the viewer can open the license page. */
  canManage?: boolean;
}>();
</script>

<template>
  <div
    class="mx-auto flex max-w-md flex-col items-center gap-3 rounded-xl border border-dashed border-border px-6 py-12 text-center"
    data-testid="feature-gate"
  >
    <span
      class="flex size-11 items-center justify-center rounded-full border border-border bg-card text-muted-foreground"
    >
      <Lock class="size-5" />
    </span>
    <h2 class="text-lg font-semibold tracking-[-0.01em]">
      {{ feature.label }} is not in your plan
    </h2>
    <p class="text-sm text-muted-foreground">
      This area needs a license that includes it. Your data and ingest keep
      working.
    </p>
    <code class="font-mono text-[11px] text-muted-foreground">{{
      feature.name
    }}</code>
    <Button v-if="canManage" variant="outline" data-testid="feature-gate-cta">
      View license
    </Button>
    <p v-else class="text-xs text-muted-foreground">
      Ask an instance admin to review the license.
    </p>
  </div>
</template>
