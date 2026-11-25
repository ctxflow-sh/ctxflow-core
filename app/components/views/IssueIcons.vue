<script setup lang="ts">
/**
 * The issues of one conversation as icon + count, in the fixed state palette. "Unused context" is
 * left out unless `showUnused` (the Unused filter is on): it is a hint, not an issue.
 */
import type { OmissionCounts } from "#shared/agent-read";
import { ISSUE_LIST } from "@/lib/issues";
import { TONE_TEXT } from "@/lib/state-tone";

const props = defineProps<{ counts: OmissionCounts; showUnused?: boolean }>();

/** The issues (not the hint) the environment cannot compute: "—" would be a false "no issues". */
const missingCount = computed(
  () =>
    ISSUE_LIST.filter((i) => i.actionable && props.counts[i.kind] === null)
      .length,
);
const unmeasured = computed(
  () => missingCount.value === ISSUE_LIST.filter((i) => i.actionable).length,
);
const partial = computed(() => missingCount.value > 0 && !unmeasured.value);

const shown = computed(() =>
  ISSUE_LIST.filter(
    (i) =>
      (i.actionable || props.showUnused === true) &&
      (props.counts[i.kind] ?? 0) > 0,
  ),
);
</script>

<template>
  <ul class="flex items-center gap-3" data-testid="issue-icons">
    <li
      v-for="i in shown"
      :key="i.slug"
      :class="[
        'inline-flex items-center gap-1 text-sm tabular-nums',
        TONE_TEXT[i.tone],
      ]"
      :title="i.label"
      :data-issue="i.slug"
    >
      <component :is="i.icon" class="size-4" aria-hidden="true" />
      <span class="sr-only">{{ i.label }}:</span>{{ counts[i.kind] }}
    </li>
    <li
      v-if="shown.length === 0 && unmeasured"
      class="text-sm text-muted-foreground"
      data-testid="issues-na"
    >
      n/a
    </li>
    <li
      v-if="partial"
      class="cursor-help text-[11px] text-warning"
      title="Partial: some issue kinds cannot be measured in this environment"
      data-testid="issues-partial"
    >
      partial
    </li>
    <li
      v-if="shown.length === 0 && missingCount === 0"
      class="text-muted-foreground"
      data-testid="no-issues"
    >
      <span aria-hidden="true">—</span><span class="sr-only">No issues</span>
    </li>
  </ul>
</template>
