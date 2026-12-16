<script setup lang="ts">
/**
 * Filters of the conversations list, for the `filters` slot of a {@link Toolbar}: the Issues chips, then
 * compact User / Agent / Dates buttons (each opens its input) and one removable chip per active filter,
 * document included. The dates of the list are the range of the page (the range picker); Dates here
 * only picks what they bound. In the toolbar's sheet (`inSheet`) the same fields stack as full fields.
 */
import { ref, computed, watch } from "vue";
import { useRoute } from "vue-router";
import { CalendarDays, ChevronDown } from "@lucide/vue";
import type { IssueCounts } from "#shared/agent-read";
import FilterChip from "@/components/views/FilterChip.vue";
import IssueFilter from "@/components/views/IssueFilter.vue";
import {
  activeFilterKeys,
  type ConversationFilters,
} from "@/components/views/types";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";

const props = defineProps<{
  /** Conversations with each issue under the other filters; null while unknown (chips show no count). */
  issueCounts: IssueCounts | null;
  agents: { id: string; name: string | null; serviceName: string }[];
  /** Filters that cannot be applied because their signal is absent (e.g. end user without S2). */
  disabled?: { user?: boolean };
  /** Render the stacked fields of the toolbar's sheet instead of the inline row. */
  inSheet?: boolean;
}>();
const filters = defineModel<ConversationFilters>({ required: true });
const route = useRoute();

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
  const a = props.agents.find((x) => x.id === filters.value.agentId);
  return a === undefined ? null : (a.name ?? a.serviceName);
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

const PILL =
  "rounded-full border px-3 py-1 text-sm outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50";
const PILL_ON = "border-primary bg-accent";
const PILL_OFF = "border-border text-muted-foreground";

const BUTTON =
  "inline-flex h-7 shrink-0 items-center gap-1 rounded-md border border-border px-2 text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:opacity-50";
</script>

<template>
  <div
    v-if="inSheet"
    class="flex flex-col gap-4"
    data-testid="conversation-filters"
  >
    <div v-if="chips.length > 0" class="flex flex-wrap gap-2">
      <FilterChip
        v-for="c in chips"
        :key="c.key"
        :label="c.label"
        :testid="`filter-chip-${c.key}`"
        @remove="remove(c.key)"
      />
    </div>
    <div class="flex flex-col gap-1.5">
      <span class="text-xs text-muted-foreground">Issues</span>
      <IssueFilter
        wrap
        :active="filters.issue"
        :counts="issueCounts?.byKind ?? null"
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
      <div class="flex flex-wrap gap-2">
        <button
          type="button"
          :class="[PILL, filters.agentId === null ? PILL_ON : PILL_OFF]"
          data-testid="filter-agent-all"
          @click="filters.agentId = null"
        >
          All agents
        </button>
        <button
          v-for="a in agents"
          :key="a.id"
          type="button"
          :class="[PILL, filters.agentId === a.id ? PILL_ON : PILL_OFF]"
          :aria-current="filters.agentId === a.id ? 'true' : undefined"
          :data-testid="`filter-agent-${a.id}`"
          @click="filters.agentId = a.id"
        >
          {{ a.name ?? a.serviceName }}
        </button>
      </div>
    </div>
    <div class="flex flex-col gap-1.5">
      <span class="text-xs text-muted-foreground">Dates</span>
      <div class="flex flex-wrap gap-2" role="group" aria-label="Dates">
        <button
          v-for="m in DATE_MODES"
          :key="m.value"
          type="button"
          :class="[PILL, filters.dateMode === m.value ? PILL_ON : PILL_OFF]"
          :aria-pressed="filters.dateMode === m.value"
          :data-testid="`filter-date-mode-${m.value}`"
          @click="filters.dateMode = m.value"
        >
          {{ m.label }}
        </button>
      </div>
    </div>
  </div>
  <div
    v-else
    class="flex shrink-0 items-center gap-2"
    data-testid="conversation-filters"
  >
    <IssueFilter
      :active="filters.issue"
      :counts="issueCounts?.byKind ?? null"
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
          v-for="a in agents"
          :key="a.id"
          type="button"
          class="rounded px-2 py-1.5 text-left text-sm hover:bg-accent"
          :aria-current="filters.agentId === a.id ? 'true' : undefined"
          :data-testid="`filter-agent-${a.id}`"
          @click="filters.agentId = a.id"
        >
          {{ a.name ?? a.serviceName }}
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
