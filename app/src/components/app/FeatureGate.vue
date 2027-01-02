<script setup lang="ts">
/**
 * Empty state for a refused request: 403 `feature_not_licensed` (the feature is off) or 409
 * `limit_reached` (the plan allows no more). Generic: it takes the failed request's error and shows
 * nothing for any other error, so a page can pass every error it gets.
 */
import { ApiError } from "@/lib/errors";
import { Gauge, Lock } from "@lucide/vue";
import { computed } from "vue";
import { Button } from "@/components/ui/button";
import type { LimitData } from "@/generated/api/types.gen";
import type { ErrorData } from "#shared/generated/error-codes";

const props = defineProps<{
  /** The error of a failed API call. */
  error: unknown;
  /** Display labels of features by name. */
  featureLabels?: Readonly<Record<string, string>>;
  /** Whether the viewer can open the license page. */
  canManage?: boolean;
  /** Says what the limit is in the page's own words, instead of its name. */
  limitText?: { title: string; detail: string };
}>();

const emit = defineEmits<{ open: [] }>();

/** `data` of the 403 `LICENSE_REQUIRED`; no operation declares that error yet, so the OpenAPI document has no type for it and the error catalogue supplies it. */
type FeatureData = ErrorData["LICENSE_REQUIRED"];

/** The `data` of a refused request when it is a gate error, narrowed field by field. */
function gateOf(data: unknown): FeatureData | LimitData | null {
  if (typeof data !== "object" || data === null) return null;
  if (
    "code" in data &&
    data.code === "feature_not_licensed" &&
    "feature" in data &&
    typeof data.feature === "string"
  ) {
    return { code: data.code, feature: data.feature };
  }
  if (
    "code" in data &&
    data.code === "limit_reached" &&
    "limit" in data &&
    typeof data.limit === "string" &&
    "max" in data &&
    typeof data.max === "number"
  ) {
    return { code: data.code, limit: data.limit, max: data.max };
  }
  return null;
}

const reason = computed(() =>
  props.error instanceof ApiError ? gateOf(props.error.data) : null,
);
</script>

<template>
  <div
    v-if="reason"
    class="mx-auto flex max-w-md flex-col items-center gap-3 rounded-xl border border-dashed border-border px-6 py-12 text-center"
    :data-testid="`feature-gate-${reason.code}`"
    role="status"
  >
    <span
      class="flex size-11 items-center justify-center rounded-full border border-border bg-card text-muted-foreground"
    >
      <Lock v-if="reason.code === 'feature_not_licensed'" class="size-5" />
      <Gauge v-else class="size-5" />
    </span>
    <template v-if="reason.code === 'feature_not_licensed'">
      <h2 class="text-lg font-semibold tracking-[-0.01em]">
        {{ featureLabels?.[reason.feature] ?? reason.feature }} is not in your
        plan
      </h2>
      <p class="text-sm text-muted-foreground">
        This area is not available in your plan. Your data and ingest keep
        working.
      </p>
      <code class="font-mono text-[11px] text-muted-foreground">{{
        reason.feature
      }}</code>
    </template>
    <template v-else-if="limitText">
      <h2 class="text-lg font-semibold tracking-[-0.01em]">
        {{ limitText.title }}
      </h2>
      <p class="text-sm text-muted-foreground">{{ limitText.detail }}</p>
    </template>
    <template v-else>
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
