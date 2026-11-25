<script setup lang="ts">
/**
 * Omissions as compact linked rows: icon · name · count · bar, each opening Conversations filtered
 * by that issue. "Unused context" comes last, grey, and stays out of the issue total.
 */
import { ChevronRight } from "@lucide/vue";
import type { RouteLocationRaw } from "vue-router";
import InfoPopover from "@/components/views/InfoPopover.vue";
import type { OmissionSummary } from "#shared/omissions";
import {
  ISSUE_LIST,
  TONE_BAR,
  TONE_TEXT,
  type IssueCounts,
  type IssueSlug,
} from "@/design/ux-p1";

const props = defineProps<{
  summary: OmissionSummary;
  /** Conversations with each issue, drawn as the bar over `conversations`. */
  affected: IssueCounts;
  conversations: number;
  linkTo: (slug: IssueSlug) => RouteLocationRaw;
}>();

const rows = computed(() =>
  ISSUE_LIST.map((spec) => ({
    spec,
    count: props.summary.kinds.find((k) => k.kind === spec.kind)?.count ?? null,
    share:
      props.conversations === 0
        ? 0
        : (props.affected[spec.kind] ?? 0) / props.conversations,
  })),
);
const total = computed(() =>
  rows.value
    .filter((r) => r.spec.actionable)
    .reduce((n, r) => n + (r.count ?? 0), 0),
);
</script>

<template>
  <section
    class="rounded-lg border border-border bg-card"
    data-testid="issue-rows"
  >
    <h3
      class="flex items-center gap-1.5 px-4 pt-4 pb-2 sm:px-5 text-sm font-medium"
    >
      Issues
      <span
        class="text-muted-foreground tabular-nums"
        data-testid="issue-total"
        >{{ total }}</span
      >
      <InfoPopover label="Issues" class="ml-auto" testid="issue-rows-info">
        <p v-for="r in rows" :key="r.spec.slug">
          <strong class="font-medium">{{ r.spec.label }}.</strong>
          {{ r.spec.info }}
        </p>
        <p class="text-muted-foreground">
          Count: items. Bar: share of conversations with the issue. "Unused
          context" is not added to the total.
        </p>
      </InfoPopover>
    </h3>
    <ul>
      <li
        v-for="r in rows"
        :key="r.spec.slug"
        :class="!r.spec.actionable ? 'border-t border-border' : ''"
      >
        <NuxtLink
          :to="linkTo(r.spec.slug)"
          class="group grid grid-cols-[1.25rem_minmax(0,1fr)_2rem_2.5rem_1rem] items-center gap-3 px-4 sm:grid-cols-[1.25rem_minmax(0,1fr)_3rem_minmax(0,6rem)_1rem] sm:px-5 py-2.5 transition-colors hover:bg-accent/30"
          :data-testid="`issue-row-${r.spec.slug}`"
        >
          <component
            :is="r.spec.icon"
            :class="['size-4', TONE_TEXT[r.spec.tone]]"
            aria-hidden="true"
          />
          <span
            class="truncate text-sm"
            :class="r.spec.actionable ? '' : 'text-muted-foreground'"
            >{{ r.spec.label }}</span
          >
          <span
            class="text-right text-sm font-semibold tabular-nums"
            :class="
              r.spec.actionable && (r.count ?? 0) > 0
                ? TONE_TEXT[r.spec.tone]
                : 'text-muted-foreground'
            "
            >{{ r.count ?? "n/a" }}</span
          >
          <span class="h-1 overflow-hidden rounded-full bg-muted">
            <span
              class="block h-full rounded-full"
              :class="TONE_BAR[r.spec.tone]"
              :style="{ width: `${Math.round(r.share * 100)}%` }"
            />
          </span>
          <ChevronRight
            class="size-4 text-muted-foreground transition-transform group-hover:translate-x-0.5 group-hover:text-primary"
            aria-hidden="true"
          />
        </NuxtLink>
      </li>
    </ul>
  </section>
</template>
