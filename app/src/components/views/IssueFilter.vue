<script setup lang="ts">
/**
 * Issues filter of Conversations: one chip per issue, single choice, kept in `?issue=`. Each chip
 * shows how many conversations have the issue. What each issue means lives in the (i) only.
 */

import { RouterLink } from "vue-router";
import type { LocationQuery } from "vue-router";
import InfoPopover from "@/components/views/InfoPopover.vue";
import type { OmissionCounts } from "#shared/agent-read";
import type { OmissionKind } from "#shared/omissions";
import { ISSUE_LIST, type IssueSlug } from "@/lib/issues";
import { TONE_TEXT } from "@/lib/state-tone";

const props = defineProps<{
  active: IssueSlug | null;
  /** Conversations per kind under the other filters; null while unknown (no counts, every chip enabled). */
  counts: OmissionCounts | null;
  /** Kinds the environment cannot compute; their chips are disabled. A null count of any other kind shows no number. */
  unavailable?: readonly OmissionKind[];
  /** Kinds whose count is an undercount: the chip shows "n+" and the reason as its tooltip. */
  partial?: readonly { kind: OmissionKind; reason: string }[];
  /** Current query; the chips change `issue` only and keep the other filters. */
  query: LocationQuery;
  /** Wrap onto several lines (in the filters sheet) instead of staying on one row of the toolbar. */
  wrap?: boolean;
}>();

const partialOf = (kind: OmissionKind): string | undefined =>
  props.partial?.find((p) => p.kind === kind)?.reason;

function withIssue(slug: IssueSlug | null): LocationQuery {
  // A new issue starts at the newest page: the cursor of the old list does not apply.
  const rest = Object.fromEntries(
    Object.entries(props.query).filter(
      ([k]) => k !== "issue" && k !== "cursor",
    ),
  );
  return slug === null ? rest : { ...rest, issue: slug };
}

const ACTIVE_RING: Record<string, string> = {
  attention: "border-warning/70 bg-warning/10",
  failed: "border-destructive/70 bg-destructive/10",
  neutral: "border-muted-foreground/60 bg-muted",
};
</script>

<template>
  <nav
    aria-label="Filter by issue"
    :class="['flex items-center gap-1.5', wrap ? 'flex-wrap' : 'shrink-0']"
    data-testid="issue-filter"
  >
    <RouterLink
      :to="{ query: withIssue(null) }"
      :aria-current="active === null ? 'true' : undefined"
      :class="[
        'inline-flex min-h-6 min-w-6 shrink-0 items-center justify-center rounded-full border px-2.5 py-0.5 text-xs transition-colors',
        active === null
          ? 'border-foreground/40 bg-secondary text-foreground'
          : 'border-border text-muted-foreground hover:text-foreground',
      ]"
      data-testid="issue-chip-all"
      >All</RouterLink
    >
    <template v-for="i in ISSUE_LIST" :key="i.slug">
      <span
        v-if="unavailable?.includes(i.kind) === true"
        class="inline-flex shrink-0 items-center gap-1.5 rounded-full border border-dashed border-border px-2.5 py-0.5 text-xs text-muted-foreground opacity-70"
        title="Not available in this environment"
        aria-disabled="true"
        :aria-current="active === i.slug ? 'true' : undefined"
        data-status="unavailable"
        :data-testid="`issue-chip-${i.slug}`"
      >
        <component :is="i.icon" class="size-3.5" aria-hidden="true" />
        {{ i.label }}
        <span>n/a</span>
      </span>
      <RouterLink
        v-else
        :to="{ query: withIssue(active === i.slug ? null : i.slug) }"
        :aria-current="active === i.slug ? 'true' : undefined"
        :class="[
          'inline-flex min-h-6 shrink-0 items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-xs transition-colors',
          active === i.slug
            ? `${ACTIVE_RING[i.tone]} text-foreground`
            : 'border-border text-muted-foreground hover:text-foreground',
        ]"
        :title="partialOf(i.kind)"
        :data-testid="`issue-chip-${i.slug}`"
      >
        <component
          :is="i.icon"
          :class="['size-3.5', TONE_TEXT[i.tone]]"
          aria-hidden="true"
        />
        {{ i.label }}
        <span
          v-if="counts !== null && counts[i.kind] !== null"
          class="tabular-nums"
          :class="
            (counts[i.kind] ?? 0) > 0
              ? TONE_TEXT[i.tone]
              : 'text-muted-foreground'
          "
          >{{ counts[i.kind]
          }}{{ partialOf(i.kind) === undefined ? "" : "+" }}</span
        >
      </RouterLink>
    </template>
    <InfoPopover label="Issues" class="shrink-0" testid="issue-filter-info">
      <dl class="flex flex-col gap-2">
        <div v-for="i in ISSUE_LIST" :key="i.slug">
          <dt :class="['flex items-center gap-1.5 font-medium']">
            <component
              :is="i.icon"
              :class="['size-3.5', TONE_TEXT[i.tone]]"
              aria-hidden="true"
            />{{ i.label }}
          </dt>
          <dd class="text-muted-foreground">{{ i.info }}</dd>
        </div>
      </dl>
      <p class="text-muted-foreground">
        The number on a chip counts conversations. Codes:
        <code class="font-mono text-xs">stale_context</code>,
        <code class="font-mono text-xs">no_retrieval</code>,
        <code class="font-mono text-xs">tool_failed</code>,
        <code class="font-mono text-xs">retrieval_failed</code>.
      </p>
    </InfoPopover>
  </nav>
</template>
