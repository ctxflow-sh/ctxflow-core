<script setup lang="ts">
/**
 * Omissions as compact linked rows: icon · name · count · bar, each opening Conversations filtered
 * by that issue. A kind the
 * environment cannot compute is a row with "n/a" and its reason, never a 0.
 */
import { RouterLink } from "vue-router";
import { computed } from "vue";
import { ChevronRight } from "@lucide/vue";
import type { RouteLocationRaw } from "vue-router";
import InfoPopover from "@/components/views/InfoPopover.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import type { OmissionKind } from "#shared/omissions";
import { ISSUE_LIST, type IssueSlug } from "@/lib/issues";
import { TONE_BAR, TONE_TEXT } from "@/lib/state-tone";
import type {
  AnalyticsOmissionCounts as OmissionCounts,
  AnalyticsOmissionKindSummaryBody as OmissionKindSummary,
} from "@/generated/api/types.gen";

defineEmits<{ retry: [] }>();
const props = defineProps<{
  /** The kinds to show (the summary of the environment, minus those folded into a missing-signal line). */
  kinds: OmissionKindSummary[];
  /** Conversations with each issue, drawn as the bar over `conversations`; null while unknown. */
  affected: OmissionCounts | null;
  conversations: number;
  /** Kinds whose share of conversations is an undercount, with why. */
  affectedPartial?: readonly { kind: OmissionKind; reason: string }[];
  /** The counts behind the bars could not be loaded. */
  countsFailed: boolean;
  /** An issue kind is n/a (or folded into a missing-signal line): the total does not cover it. */
  partial: boolean;
  linkTo: (slug: IssueSlug) => RouteLocationRaw;
}>();

const rows = computed(() =>
  ISSUE_LIST.flatMap((spec) => {
    const kind = props.kinds.find((k) => k.kind === spec.kind);
    if (kind === undefined) return [];
    const affected = props.affected?.[spec.kind] ?? 0;
    return [
      {
        spec,
        kind,
        share: props.conversations === 0 ? 0 : affected / props.conversations,
      },
    ];
  }),
);
const measured = computed(() =>
  rows.value.some((r) => r.kind.status === "available"),
);
</script>

<template>
  <Panel data-testid="issue-rows">
    <template #header>
      <PanelHeader title="Issues">
        <span
          v-if="measured && partial"
          class="cursor-help text-[11px] font-normal text-warning"
          title="Partial: some issue kinds are not measured here or are counted on part of the range"
          data-testid="issue-total-partial"
          >partial</span
        >
        <InfoPopover label="Issues" testid="issue-rows-info">
          <p v-for="r in rows" :key="r.spec.slug">
            <strong class="font-medium">{{ r.spec.label }}.</strong>
            {{ r.spec.info }}
          </p>
          <p class="text-muted-foreground">
            Each count has its own unit: items, turns or calls. Bar: share of
            conversations with the issue.
          </p>
        </InfoPopover>
      </PanelHeader>
    </template>
    <p
      v-if="countsFailed"
      class="flex items-center gap-2 px-3.5 py-1.5 text-xs text-destructive"
      role="alert"
      data-testid="issue-counts-error"
    >
      The bars could not be loaded.
      <button
        type="button"
        class="text-primary underline-offset-2 hover:underline"
        @click="$emit('retry')"
      >
        Retry
      </button>
    </p>
    <ul class="grid 2xl:grid-cols-2">
      <li
        v-for="r in rows"
        :key="r.spec.slug"
        class="border-b border-border/60 2xl:odd:border-r 2xl:last:border-r-0"
        :data-testid="`issue-row-${r.spec.slug}`"
        :data-status="r.kind.status"
      >
        <RouterLink
          v-if="r.kind.status === 'available'"
          :to="linkTo(r.spec.slug)"
          class="group grid grid-cols-[1.25rem_minmax(0,1fr)_4.5rem_2.5rem_1rem] items-center gap-3 px-3.5 py-1.5 transition-colors hover:bg-accent/30 sm:grid-cols-[1.25rem_minmax(0,1fr)_5.5rem_minmax(0,5rem)_1rem]"
          data-testid="issue-row-link"
        >
          <component
            :is="r.spec.icon"
            :class="['size-4', TONE_TEXT[r.spec.tone]]"
            aria-hidden="true"
          />
          <span class="truncate text-[13px]">{{ r.spec.label }}</span>
          <span
            class="text-right font-mono text-[13px] font-medium tabular-nums"
            :class="
              (r.kind.count ?? 0) > 0
                ? TONE_TEXT[r.spec.tone]
                : 'text-muted-foreground'
            "
            :title="r.kind.partialReason ?? undefined"
            data-testid="issue-count"
            >{{ r.kind.count }}{{ r.kind.partialReason === null ? "" : "+"
            }}<span
              class="ml-1 text-[11px] font-normal text-muted-foreground"
              >{{
                (r.kind.count ?? 0) === 1 ? r.spec.unit[0] : r.spec.unit[1]
              }}</span
            ></span
          >
          <span v-if="affected === null" aria-hidden="true" />
          <span
            v-else
            class="h-1 overflow-hidden rounded-full bg-muted"
            :title="
              affectedPartial?.find((p) => p.kind === r.spec.kind)?.reason
            "
          >
            <span
              class="block h-full rounded-full"
              :class="TONE_BAR[r.spec.tone]"
              :style="{ width: `${Math.round(r.share * 100)}%` }"
            />
          </span>
          <ChevronRight
            class="size-3.5 text-muted-foreground transition-transform group-hover:translate-x-0.5 group-hover:text-primary"
            aria-hidden="true"
          />
        </RouterLink>
        <div v-else class="flex flex-col gap-0.5 px-3.5 py-1.5">
          <div class="flex items-center gap-3">
            <component
              :is="r.spec.icon"
              class="size-4 text-muted-foreground"
              aria-hidden="true"
            />
            <span
              class="min-w-0 flex-1 truncate text-[13px] text-muted-foreground"
              >{{ r.spec.label }}</span
            >
            <span class="text-[13px] text-muted-foreground">n/a</span>
          </div>
          <p
            class="flex items-center gap-1 pl-7 text-xs text-muted-foreground"
            data-testid="issue-row-reason"
          >
            Not measured here. It needs {{ r.spec.needs }}.
            <InfoPopover
              :label="r.spec.label"
              :text="r.kind.reason"
              :unlocked-by="r.kind.unlockedBy"
              :testid="`issue-row-${r.spec.slug}-info`"
            />
          </p>
        </div>
      </li>
    </ul>
  </Panel>
</template>
