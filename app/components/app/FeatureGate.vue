<script setup lang="ts">
/**
 * Empty state for a refused request: 403 `feature_not_licensed` (the feature is off) or 409
 * `limit_reached` (the plan allows no more). Generic: it takes the failed request's error and shows
 * nothing for any other error, so a page can pass every error it gets.
 */
import { Gauge, Lock } from "@lucide/vue";
import { Button } from "@/components/ui/button";
import { featureOf, gateReason } from "@/lib/license-view";

const props = defineProps<{
  /** The error of a failed `$fetch`. */
  error: unknown;
  /** Display labels of features by name. */
  featureLabels?: Readonly<Record<string, string>>;
  /** Whether the viewer can open the license page. */
  canManage?: boolean;
}>();

const emit = defineEmits<{ open: [] }>();

const reason = computed(() => gateReason(props.error));
const feature = computed(() =>
  reason.value?.kind === "feature"
    ? featureOf(reason.value.feature, props.featureLabels ?? {})
    : null,
);
</script>

<template>
  <div
    v-if="reason"
    class="mx-auto flex max-w-md flex-col items-center gap-3 rounded-xl border border-dashed border-border px-6 py-12 text-center"
    :data-testid="`feature-gate-${reason.kind}`"
    role="status"
  >
    <span
      class="flex size-11 items-center justify-center rounded-full border border-border bg-card text-muted-foreground"
    >
      <Lock v-if="reason.kind === 'feature'" class="size-5" />
      <Gauge v-else class="size-5" />
    </span>
    <template v-if="reason.kind === 'feature' && feature">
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
    </template>
    <template v-else-if="reason.kind === 'limit'">
      <h2 class="text-lg font-semibold tracking-[-0.01em]">Limit reached</h2>
      <p class="text-sm text-muted-foreground">
        Your plan allows
        <span class="font-mono" data-testid="feature-gate-max">{{
          reason.max
        }}</span>
        for <code class="font-mono text-[13px]">{{ reason.limit }}</code>.
        Existing data stays; you cannot add more until you are under the limit.
      </p>
    </template>
    <Button
      v-if="canManage"
      variant="outline"
      data-testid="feature-gate-cta"
      @click="emit('open')"
    >
      View license
    </Button>
    <p v-else class="text-xs text-muted-foreground">
      Ask an instance administrator to review the license.
    </p>
  </div>
</template>
