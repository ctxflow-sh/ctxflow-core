<script setup lang="ts">
/** Filters of the conversations list: end user, agent and date range. */
import { X } from "@lucide/vue";
import type { OmissionCounts } from "#shared/agent-read";
import IssueFilter from "@/components/views/IssueFilter.vue";
import type { ConversationFilters } from "@/components/views/types";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";

defineProps<{
  /** Conversations with each issue under the other filters; null while unknown (chips show no count). */
  issueCounts: OmissionCounts | null;
  agents: { id: number; name: string | null; serviceName: string }[];
  /** Filters that cannot be applied because their signal is absent (e.g. end user without S2). */
  disabled?: { user?: boolean };
}>();
const filters = defineModel<ConversationFilters>({ required: true });

const ALL = "all";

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

const route = useRoute();
const NO_COUNTS: OmissionCounts = {
  context_ignored: null,
  no_retrieval: null,
  tool_failed: null,
  stale_context: null,
};

/** Clears every filter. */
function reset(): void {
  filters.value = {
    principalRef: "",
    agentId: null,
    from: "",
    to: "",
    dateMode: "started",
    issue: null,
    document: "",
  };
}
const active = computed(
  () =>
    filters.value.principalRef !== "" ||
    filters.value.agentId !== null ||
    filters.value.from !== "" ||
    filters.value.to !== "" ||
    filters.value.dateMode !== "started" ||
    filters.value.issue !== null ||
    filters.value.document !== "",
);

const DATE_MODES = [
  { value: "started", label: "Started in range" },
  { value: "active", label: "Active in range" },
] as const;
</script>

<template>
  <form
    class="mb-4 flex flex-col gap-3"
    data-testid="conversation-filters"
    @submit.prevent
  >
    <IssueFilter
      :active="filters.issue"
      :counts="issueCounts ?? NO_COUNTS"
      :query="route.query"
    />
    <div class="flex flex-wrap items-end gap-3">
      <div class="flex w-48 flex-col gap-1.5">
        <Label for="f-user" class="text-xs text-muted-foreground"
          >End user</Label
        >
        <Input
          id="f-user"
          v-model="userDraft"
          placeholder="usr_4821"
          class="h-9 font-mono text-[13px]"
          :disabled="disabled?.user"
          :title="disabled?.user ? 'Needs S2 Identity' : undefined"
          data-testid="filter-user"
          @blur="applyUser"
          @keydown.enter.prevent="applyUser"
        />
      </div>
      <div class="flex w-52 flex-col gap-1.5">
        <Label for="f-agent" class="text-xs text-muted-foreground">Agent</Label>
        <Select
          :model-value="
            filters.agentId === null ? ALL : String(filters.agentId)
          "
          @update:model-value="
            (v) => (filters.agentId = v === ALL ? null : Number(v))
          "
        >
          <SelectTrigger
            id="f-agent"
            class="h-9 w-full"
            data-testid="filter-agent"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem :value="ALL">All agents</SelectItem>
            <SelectItem v-for="a in agents" :key="a.id" :value="String(a.id)">
              {{ a.name ?? a.serviceName }}
            </SelectItem>
          </SelectContent>
        </Select>
      </div>
      <div class="flex flex-col gap-1.5">
        <Label for="f-from" class="text-xs text-muted-foreground">From</Label>
        <Input
          id="f-from"
          v-model="filters.from"
          type="date"
          class="h-9 w-40"
          data-testid="filter-from"
        />
      </div>
      <div class="flex flex-col gap-1.5">
        <Label for="f-to" class="text-xs text-muted-foreground">To</Label>
        <Input
          id="f-to"
          v-model="filters.to"
          type="date"
          class="h-9 w-40"
          data-testid="filter-to"
        />
      </div>
      <div class="flex w-44 flex-col gap-1.5">
        <Label for="f-date-mode" class="text-xs text-muted-foreground"
          >Dates</Label
        >
        <Select
          :model-value="filters.dateMode"
          @update:model-value="
            (v) => (filters.dateMode = v === 'active' ? 'active' : 'started')
          "
        >
          <SelectTrigger
            id="f-date-mode"
            class="h-9 w-full"
            data-testid="filter-date-mode"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem v-for="m in DATE_MODES" :key="m.value" :value="m.value">
              {{ m.label }}
            </SelectItem>
          </SelectContent>
        </Select>
      </div>
      <Button
        v-if="active"
        variant="ghost"
        size="sm"
        type="button"
        data-testid="filter-reset"
        @click="reset"
      >
        <X /> Clear
      </Button>
      <button
        v-if="filters.document !== ''"
        type="button"
        class="inline-flex h-9 max-w-full items-center gap-1 rounded-md bg-secondary px-2.5 text-sm"
        :aria-label="`Remove filter document ${filters.document}`"
        data-testid="filter-chip-document"
        @click="filters.document = ''"
      >
        <span class="truncate">Document: {{ filters.document }}</span>
        <X class="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
      </button>
    </div>
  </form>
</template>
