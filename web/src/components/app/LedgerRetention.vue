<script setup lang="ts">
/**
 * Ledger retention of one environment: a number of days or "keep forever". Styled like the text
 * retention of the project page. Presentational: `save` carries the days, or null for forever.
 */
import { computed, ref, watch } from "vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { OWNER_OR_ADMIN_ONLY } from "@/lib/account-data";
import { integerRangeError, parseNumberInput } from "@/lib/validation";
import { MAX_LEDGER_RETENTION_DAYS } from "#shared/tenancy";

const props = withDefaults(
  defineProps<{
    /** Slug of the environment, used in ids. */
    slug: string;
    /** Saved value: days, or null to keep forever. */
    days: number | null;
    canEdit?: boolean;
    saving?: boolean;
  }>(),
  { canEdit: true, saving: false },
);
const emit = defineEmits<{ save: [days: number | null] }>();

const DEFAULT_DAYS = 90;
const forever = ref(props.days === null);
const draft = ref<number | null>(props.days ?? DEFAULT_DAYS);
/** Last valid value, shown in the live description while the field is invalid. */
const lastValid = ref<number>(props.days ?? DEFAULT_DAYS);
watch(
  () => props.days,
  (d) => {
    forever.value = d === null;
    draft.value = d ?? DEFAULT_DAYS;
    lastValid.value = d ?? DEFAULT_DAYS;
  },
);

const draftError = computed(() =>
  integerRangeError(draft.value, 1, MAX_LEDGER_RETENTION_DAYS),
);
const rangeError = computed(() => (forever.value ? null : draftError.value));
const valid = computed(() => rangeError.value === null);
watch(draft, (d) => {
  if (d !== null && draftError.value === null) lastValid.value = d;
});
const next = computed(() => (forever.value ? null : draft.value));
const dirty = computed(() => next.value !== props.days);
const shortens = computed(
  () => next.value !== null && (props.days === null || next.value < props.days),
);
</script>

<template>
  <form
    class="flex flex-col gap-4"
    :data-testid="`ledger-retention-${slug}`"
    @submit.prevent="valid && dirty && emit('save', next)"
  >
    <div class="flex items-start justify-between gap-4">
      <div class="flex flex-col gap-1">
        <Label :for="`ledger-forever-${slug}`">Keep the ledger forever</Label>
        <p
          class="text-sm text-muted-foreground"
          :data-testid="`ledger-help-${slug}`"
        >
          <template v-if="forever"
            >Evidence of this environment is never deleted by age.</template
          >
          <template v-else
            >Evidence older than {{ lastValid }} days is deleted. The chain
            still verifies from the oldest row kept.</template
          >
        </p>
      </div>
      <Switch
        :id="`ledger-forever-${slug}`"
        :model-value="forever"
        :disabled="!canEdit || saving"
        :data-testid="`ledger-forever-${slug}`"
        @update:model-value="(v: boolean) => (forever = v)"
      />
    </div>
    <div class="flex items-end gap-3">
      <div v-if="!forever" class="flex flex-col gap-1.75">
        <Label :for="`ledger-days-${slug}`">Keep evidence (days)</Label>
        <Input
          :id="`ledger-days-${slug}`"
          :model-value="draft ?? ''"
          type="number"
          min="1"
          :max="MAX_LEDGER_RETENTION_DAYS"
          class="w-28 tabular-nums"
          :aria-invalid="rangeError !== null"
          :aria-describedby="
            rangeError !== null ? `ledger-days-error-${slug}` : undefined
          "
          :disabled="!canEdit || saving || forever"
          :data-testid="`ledger-days-${slug}`"
          @update:model-value="
            (v: string | number) => (draft = parseNumberInput(v))
          "
        />
      </div>
      <Button
        v-if="canEdit"
        type="submit"
        variant="outline"
        :disabled="saving || !valid || !dirty"
        aria-label="Save ledger retention"
        :data-testid="`ledger-save-${slug}`"
      >
        Save
      </Button>
    </div>
    <p
      v-if="!canEdit"
      class="text-sm text-muted-foreground"
      :data-testid="`ledger-readonly-${slug}`"
    >
      {{ OWNER_OR_ADMIN_ONLY }}
    </p>
    <p
      v-if="rangeError !== null"
      :id="`ledger-days-error-${slug}`"
      class="text-sm text-destructive"
      :data-testid="`ledger-days-error-${slug}`"
    >
      {{ rangeError }}
    </p>
    <p
      v-if="valid && shortens && dirty"
      class="text-sm text-warning"
      :data-testid="`ledger-warning-${slug}`"
    >
      Rows older than the new limit are deleted at the next daily sweep.
    </p>
  </form>
</template>
