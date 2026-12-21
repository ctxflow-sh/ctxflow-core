<script setup lang="ts">
/**
 * Ledger retention of one environment: a number of days or "keep forever". Rows of a settings section. Presentational: `save` carries the days, or null for forever.
 */
import { computed, ref, watch } from "vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import LedgerSeqLink from "@/components/ledger/LedgerSeqLink.vue";
import SettingsRow from "@/components/views/SettingsRow.vue";
import { OWNER_OR_ADMIN_ONLY } from "@/lib/account-data";
import { plural } from "@/lib/format";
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
    /** Ledger seq of the oldest event kept; null when the ledger has none or it is not known. */
    oldestSeq?: number | null;
  }>(),
  { canEdit: true, saving: false, oldestSeq: null },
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
    class="flex flex-col"
    :data-testid="`ledger-retention-${slug}`"
    @submit.prevent="valid && dirty && emit('save', next)"
  >
    <SettingsRow
      label="Keep the ledger forever"
      :for="`ledger-forever-${slug}`"
    >
      <div class="flex items-center gap-3">
        <Switch
          :id="`ledger-forever-${slug}`"
          :model-value="forever"
          :disabled="!canEdit || saving"
          :data-testid="`ledger-forever-${slug}`"
          @update:model-value="(v: boolean) => (forever = v)"
        />
        <p
          class="text-xs text-muted-foreground"
          :data-testid="`ledger-help-${slug}`"
        >
          <template v-if="forever"
            >Evidence of this environment is never deleted by age.</template
          >
          <template v-else
            >Evidence older than {{ plural(lastValid, "day") }} is deleted. The
            chain still verifies from the oldest row kept.</template
          >
          <LedgerSeqLink
            :seq="oldestSeq"
            :label="`Oldest event kept (#${oldestSeq})`"
            :testid="`ledger-oldest-link-${slug}`"
            class="ml-1"
          />
        </p>
      </div>
    </SettingsRow>
    <SettingsRow
      v-if="!forever"
      label="Keep evidence (days)"
      :for="`ledger-days-${slug}`"
    >
      <Input
        :id="`ledger-days-${slug}`"
        size="sm"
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
    </SettingsRow>
    <div
      class="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-border px-3.5 py-2"
    >
      <Button
        v-if="canEdit"
        type="submit"
        variant="outline"
        size="sm"
        :disabled="saving || !valid || !dirty"
        aria-label="Save ledger retention"
        :data-testid="`ledger-save-${slug}`"
      >
        Save
      </Button>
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
        Rows older than the new limit stop showing now and are deleted later by
        a background sweep.
      </p>
    </div>
  </form>
</template>
