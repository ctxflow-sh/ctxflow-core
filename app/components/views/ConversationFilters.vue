<script setup lang="ts">
/**
 * Filters of the conversations list: the Issues chips, then compact User / Agent / Dates buttons
 * (each opens its input) and one removable chip per active filter, document included.
 */
import { CalendarDays, ChevronDown, X } from "@lucide/vue";
import type { IssueCounts } from "#shared/agent-read";
import {
  fromLocalInput,
  isTimeBound,
  rangeText,
  toLocalInput,
} from "@/lib/range";
import IssueFilter from "@/components/views/IssueFilter.vue";
import type { ConversationFilters } from "@/components/views/types";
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
  agents: { id: number; name: string | null; serviceName: string }[];
  /** Filters that cannot be applied because their signal is absent (e.g. end user without S2). */
  disabled?: { user?: boolean };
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
const rangeLabel = computed(() =>
  rangeText(filters.value.from, filters.value.to),
);
/** A bound is a full time (a link from Usage): the inputs then take times (UTC), never a day mixed with a time. */
const timed = computed(
  () => isTimeBound(filters.value.from) || isTimeBound(filters.value.to),
);
const datesActive = computed(
  () => rangeLabel.value !== null || filters.value.dateMode !== "started",
);
/** Removable chips, one per active filter. */
const chips = computed(() => {
  const f = filters.value;
  return [
    f.principalRef === ""
      ? null
      : { key: "user", label: `User: ${f.principalRef}` },
    agentName.value === null
      ? null
      : { key: "agent", label: `Agent: ${agentName.value}` },
    datesActive.value
      ? {
          key: "dates",
          label: `${filters.value.dateMode === "active" ? "Active" : "Started"}: ${rangeLabel.value ?? "any date"}`,
        }
      : null,
    f.document === ""
      ? null
      : { key: "document", label: `Document: ${f.document}` },
  ].filter((c) => c !== null);
});

/** Clears the filter behind a chip. */
function remove(key: string): void {
  const f = filters.value;
  if (key === "user") f.principalRef = "";
  else if (key === "agent") f.agentId = null;
  else if (key === "document") f.document = "";
  else {
    f.from = "";
    f.to = "";
    f.dateMode = "started";
  }
}

const BUTTON =
  "inline-flex h-8 items-center gap-1 rounded-md border border-border px-2.5 text-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:opacity-50";
</script>

<template>
  <div class="mb-3 flex flex-col gap-3" data-testid="conversation-filters">
    <IssueFilter
      :active="filters.issue"
      :counts="issueCounts?.byKind ?? null"
      :query="route.query"
    />
    <div class="flex flex-wrap items-center gap-2">
      <Popover>
        <PopoverTrigger as-child>
          <button
            type="button"
            :class="BUTTON"
            :disabled="disabled?.user"
            :title="disabled?.user ? 'Needs S2 Identity' : undefined"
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
              rangeLabel ?? "All dates"
            }}
          </button>
        </PopoverTrigger>
        <PopoverContent align="start" class="flex w-64 flex-col gap-3">
          <div class="flex flex-col gap-1.5">
            <Label for="f-from" class="text-xs text-muted-foreground"
              >From</Label
            >
            <Input
              v-if="timed"
              id="f-from"
              :model-value="toLocalInput(filters.from, 'from')"
              type="datetime-local"
              class="h-9"
              data-testid="filter-from"
              @update:model-value="
                (v) => (filters.from = fromLocalInput(String(v)))
              "
            />
            <Input
              v-else
              id="f-from"
              v-model="filters.from"
              type="date"
              class="h-9"
              data-testid="filter-from"
            />
          </div>
          <div class="flex flex-col gap-1.5">
            <Label for="f-to" class="text-xs text-muted-foreground">To</Label>
            <Input
              v-if="timed"
              id="f-to"
              :model-value="toLocalInput(filters.to, 'to')"
              type="datetime-local"
              class="h-9"
              data-testid="filter-to"
              @update:model-value="
                (v) => (filters.to = fromLocalInput(String(v)))
              "
            />
            <Input
              v-else
              id="f-to"
              v-model="filters.to"
              type="date"
              class="h-9"
              data-testid="filter-to"
            />
            <p v-if="timed" class="text-xs text-muted-foreground">
              Times are UTC.
            </p>
          </div>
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
      <button
        v-for="c in chips"
        :key="c.key"
        type="button"
        class="inline-flex max-w-full items-center gap-1 rounded-md bg-secondary px-2.5 py-1 text-sm"
        :aria-label="`Remove filter ${c.label}`"
        :data-testid="`filter-chip-${c.key}`"
        @click="remove(c.key)"
      >
        <span class="truncate">{{ c.label }}</span><X
          class="size-3.5 shrink-0 text-muted-foreground"
          aria-hidden="true"
        />
      </button>
    </div>
  </div>
</template>
