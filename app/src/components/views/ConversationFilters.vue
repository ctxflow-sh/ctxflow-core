<script setup lang="ts">
/**
 * Filters of the conversations list, for the `filters` slot of a {@link Toolbar}: the Issues chips, then
 * compact User / Agent / Dates buttons (each opens its input) and one removable chip per active filter, document
 * included. The dates of the list are the range of the page (the range picker); Dates here only picks what they bound.
 * The prompt filter and its chips are a {@link PromptFilter} at the start of the toolbar row. In the toolbar's sheet
 * (`inSheet`) the same fields stack as full fields, the prompt among them.
 */
import { ref, computed, watch } from "vue";
import { useRoute } from "vue-router";
import { CalendarDays, ChevronDown } from "@lucide/vue";
import ChipGroup from "@/components/views/ChipGroup.vue";
import FilterChip from "@/components/views/FilterChip.vue";
import ScoreFilter from "@/components/scores/ScoreFilter.vue";
import IssueFilter from "@/components/views/IssueFilter.vue";
import PromptFilter from "@/components/views/PromptFilter.vue";
import {
  activeFilterKeys,
  promptChips,
  removePromptChip,
  type ConversationFilters,
} from "@/components/views/types";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import type { AnalyticsIssueCounts as IssueCounts } from "@/generated/api/types.gen";
import { agentLabel } from "@/lib/format";

const props = defineProps<{
  /** Conversations with each issue under the other filters; null while unknown (chips show no count). */
  issueCounts: IssueCounts | null;
  agents: { id: string; name: string | null }[];
  /** Filters that cannot be applied because their signal is absent (e.g. end user without identity). */
  disabled?: { user?: boolean };
  projectId: string;
  /** Render the stacked fields of the toolbar's sheet instead of the inline row. */
  inSheet?: boolean;
}>();
const filters = defineModel<ConversationFilters>({ required: true });
const route = useRoute();

/** The issue counts cannot take the prompt filter: under it the chips show none rather than wrong ones. */
const shownCounts = computed(() =>
  filters.value.prompt === "" ? (props.issueCounts?.byKind ?? null) : null,
);
const countsNote = computed(() =>
  filters.value.prompt === ""
    ? undefined
    : "There are no numbers while a prompt filter is on.",
);

/** What the user field holds while typing; it applies on Enter or blur, not per keystroke. */
const userDraft = ref(filters.value.principalRef);
watch(
  () => filters.value.principalRef,
  (v) => (userDraft.value = v),
);
function applyUser(): void {
  const next = userDraft.value.trim();
  if (next !== filters.value.principalRef) filters.value.principalRef = next;
}

const DATE_MODES = [
  { value: "started", label: "Started in range" },
  { value: "active", label: "Active in range" },
] as const;

const agentName = computed(() => {
  const agent = props.agents.find((x) => x.id === filters.value.agentId);
  return agent === undefined ? null : agentLabel(agent);
});
const dateModeLabel = computed(
  () => DATE_MODES.find((m) => m.value === filters.value.dateMode)?.label ?? "",
);
/** Removable chips, one per active filter but the issue (its chip row is the Issues filter). */
const chips = computed(() =>
  activeFilterKeys(filters.value).flatMap(
    (key): { key: string; label: string }[] => {
      const f = filters.value;
      if (key === "user") return [{ key, label: `User: ${f.principalRef}` }];
      if (key === "agent" && agentName.value !== null)
        return [{ key, label: `Agent: ${agentName.value}` }];
      if (key === "dates") return [{ key, label: dateModeLabel.value }];
      if (key === "document")
        return [{ key, label: `Document: ${f.document}` }];
      return [];
    },
  ),
);

/** Clears the filter behind a chip. */
function remove(key: string): void {
  const f = filters.value;
  if (key === "user") f.principalRef = "";
  else if (key === "agent") f.agentId = null;
  else if (key === "document") f.document = "";
  else f.dateMode = "started";
}

/** Id of the "All agents" chip (the filter holds null then). */
const ALL_AGENTS = "all";
const agentOptions = computed(() => [
  { id: ALL_AGENTS, label: "All agents" },
  ...props.agents.map((agent) => ({
    id: agent.id,
    label: agentLabel(agent),
  })),
]);
function setDateMode(id: string): void {
  const mode = DATE_MODES.find((m) => m.value === id);
  if (mode !== undefined) filters.value.dateMode = mode.value;
}

const BUTTON =
  "inline-flex h-7 shrink-0 items-center gap-1 rounded-md border border-border px-2 text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:opacity-50";
</script>

<template>
  <div
    v-if="inSheet"
    class="flex flex-col gap-4"
    data-testid="conversation-filters"
  >
    <div
      v-if="chips.length > 0 || promptChips(filters).length > 0"
      class="flex flex-wrap gap-2"
    >
      <FilterChip
        v-for="c in chips"
        :key="c.key"
        :label="c.label"
        :testid="`filter-chip-${c.key}`"
        @remove="remove(c.key)"
      />
      <FilterChip
        v-for="c in promptChips(filters)"
        :key="c.key"
        :label="c.label"
        :testid="`filter-chip-${c.key}`"
        @remove="removePromptChip(filters, c.key)"
      />
    </div>
    <div class="flex flex-col gap-1.5">
      <span class="text-xs text-muted-foreground">Issues</span>
      <IssueFilter
        wrap
        :active="filters.issue"
        :counts="shownCounts"
        :note="countsNote"
        :unavailable="issueCounts?.unavailable.map((u) => u.kind)"
        :partial="issueCounts?.partial"
        :query="route.query"
      />
    </div>
    <div class="flex flex-col gap-1.5">
      <Label for="f-user" class="text-xs text-muted-foreground">User ID</Label>
      <Input
        id="f-user"
        v-model="userDraft"
        placeholder="usr_4821"
        class="h-9 font-mono text-[13px]"
        :disabled="disabled?.user"
        :title="disabled?.user ? 'Needs the session and user ids' : undefined"
        data-testid="filter-user"
        @blur="applyUser"
        @keydown.enter.prevent="applyUser"
      />
    </div>
    <div class="flex flex-col gap-1.5">
      <span class="text-xs text-muted-foreground">Agent</span>
      <ChipGroup
        wrap
        :options="agentOptions"
        :current="filters.agentId ?? ALL_AGENTS"
        label="Agent"
        testid="filter-agent-chips"
        item-testid="filter-agent-"
        @select="(id) => (filters.agentId = id === ALL_AGENTS ? null : id)"
      />
    </div>
    <div class="flex flex-col gap-1.5">
      <span class="text-xs text-muted-foreground">Prompt</span>
      <PromptFilter v-model="filters" :project-id="projectId" in-sheet />
    </div>
    <div class="flex flex-col gap-1.5">
      <span class="text-xs text-muted-foreground">Dates</span>
      <ChipGroup
        wrap
        :options="DATE_MODES.map((m) => ({ id: m.value, label: m.label }))"
        :current="filters.dateMode"
        label="Dates"
        testid="filter-date-modes"
        item-testid="filter-date-mode-"
        @select="setDateMode"
      />
    </div>
    <ScoreFilter v-model="filters.score" :project-id="projectId" in-sheet />
  </div>
  <div
    v-else
    class="flex shrink-0 items-center gap-2"
    data-testid="conversation-filters"
  >
    <IssueFilter
      :active="filters.issue"
      :counts="shownCounts"
      :note="countsNote"
      :unavailable="issueCounts?.unavailable.map((u) => u.kind)"
      :query="route.query"
    />
    <span class="h-5 w-px shrink-0 bg-border" aria-hidden="true" />
    <Popover>
      <PopoverTrigger as-child>
        <button
          type="button"
          :class="BUTTON"
          :disabled="disabled?.user"
          :title="disabled?.user ? 'Needs the session and user ids' : undefined"
          data-testid="filter-user-button"
        >
          User<ChevronDown class="size-3.5" aria-hidden="true" />
        </button>
      </PopoverTrigger>
      <PopoverContent align="start" class="flex w-64 flex-col gap-1.5">
        <Label for="f-user" class="text-xs text-muted-foreground"
          >User ID</Label
        >
        <Input
          id="f-user"
          v-model="userDraft"
          placeholder="usr_4821"
          class="h-9 font-mono text-[13px]"
          data-testid="filter-user"
          @blur="applyUser"
          @keydown.enter.prevent="applyUser"
        />
      </PopoverContent>
    </Popover>
    <Popover>
      <PopoverTrigger as-child>
        <button type="button" :class="BUTTON" data-testid="filter-agent">
          Agent<ChevronDown class="size-3.5" aria-hidden="true" />
        </button>
      </PopoverTrigger>
      <PopoverContent align="start" class="flex w-56 flex-col gap-0.5 p-1">
        <button
          type="button"
          class="rounded px-2 py-1.5 text-left text-sm hover:bg-accent"
          data-testid="filter-agent-all"
          @click="filters.agentId = null"
        >
          All agents
        </button>
        <button
          v-for="agent in agents"
          :key="agent.id"
          type="button"
          class="rounded px-2 py-1.5 text-left text-sm hover:bg-accent"
          :aria-current="filters.agentId === agent.id ? 'true' : undefined"
          :data-testid="`filter-agent-${agent.id}`"
          @click="filters.agentId = agent.id"
        >
          {{ agentLabel(agent) }}
        </button>
      </PopoverContent>
    </Popover>
    <Popover>
      <PopoverTrigger as-child>
        <button type="button" :class="BUTTON" data-testid="filter-dates">
          <CalendarDays class="size-3.5" aria-hidden="true" />{{
            dateModeLabel
          }}
        </button>
      </PopoverTrigger>
      <PopoverContent align="start" class="flex w-56 flex-col gap-3">
        <div class="flex flex-col gap-0.5" role="group" aria-label="Dates">
          <button
            v-for="m in DATE_MODES"
            :key="m.value"
            type="button"
            class="rounded px-2 py-1.5 text-left text-sm hover:bg-accent"
            :aria-pressed="filters.dateMode === m.value"
            :class="filters.dateMode === m.value ? 'bg-secondary' : ''"
            :data-testid="`filter-date-mode-${m.value}`"
            @click="filters.dateMode = m.value"
          >
            {{ m.label }}
          </button>
        </div>
      </PopoverContent>
    </Popover>
    <FilterChip
      v-for="c in chips"
      :key="c.key"
      :label="c.label"
      :testid="`filter-chip-${c.key}`"
      @remove="remove(c.key)"
    />
  </div>
</template>
