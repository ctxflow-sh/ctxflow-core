<script setup lang="ts">
/** Conversations of an environment: filters (user, agent, dates), keyset pagination and per-row facts. */
import type { ConversationSummary } from "#shared/agent-read";
import ConversationFilters from "@/components/views/ConversationFilters.vue";
import ConversationsTable from "@/components/views/ConversationsTable.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import UnavailableBanner from "@/components/views/UnavailableBanner.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import type { ConversationFilters as Filters } from "@/components/views/types";
import { missingSignals } from "@/lib/signals";

const PAGE_SIZE = 20;
const DAY_MS = 24 * 60 * 60 * 1000;

const view = await useEnvironmentView();
useHead({ title: () => `Conversations · ${view.environment.name} · ctxflow` });
const eid = encodeURIComponent(view.environmentId);

const { data: agents } = await useFetch(`/api/environments/${eid}/agents`, {
  default: () => [],
});

const filters = ref<Filters>({
  principalRef: "",
  agentId: null,
  from: "",
  to: "",
  dateMode: "started",
});
/** The user filter needs S2: without it the field is disabled, cleared and never sent. */
const userDisabled = computed(() => !view.has("S2"));
watch(
  userDisabled,
  (off) => {
    if (off) filters.value.principalRef = "";
  },
  { immediate: true },
);

/** `from` / `to` of the API: the inputs are inclusive days, `to` is exclusive there. */
const range = computed(() => {
  const { from, to } = filters.value;
  const start = from === "" ? undefined : `${from}T00:00:00Z`;
  const end =
    to === ""
      ? undefined
      : new Date(Date.parse(`${to}T00:00:00Z`) + DAY_MS).toISOString();
  const invalid =
    start !== undefined &&
    end !== undefined &&
    Date.parse(start) >= Date.parse(end);
  return invalid ? { invalid } : { from: start, to: end, invalid };
});

/** Cursor of the page shown and the cursors of the newer pages (a keyset only goes forward). */
const cursor = ref<string | null>(null);
const newer = ref<(string | null)[]>([]);
watch(
  filters,
  () => {
    cursor.value = null;
    newer.value = [];
  },
  { deep: true },
);

const query = computed(() => ({
  limit: PAGE_SIZE,
  cursor: cursor.value ?? undefined,
  user:
    userDisabled.value || filters.value.principalRef.trim() === ""
      ? undefined
      : filters.value.principalRef.trim(),
  agent: filters.value.agentId ?? undefined,
  from: range.value.invalid ? undefined : range.value.from,
  to: range.value.invalid ? undefined : range.value.to,
  dateMode: filters.value.dateMode,
}));
const {
  data: page,
  error,
  refresh,
} = await useFetch(`/api/environments/${eid}/conversations`, { query });
const rows = computed<ConversationSummary[]>(() => page.value?.items ?? []);
const nextCursor = computed(() => page.value?.nextCursor ?? null);

function older(): void {
  if (nextCursor.value === null) return;
  newer.value.push(cursor.value);
  cursor.value = nextCursor.value;
}
function newerPage(): void {
  if (newer.value.length > 0) cursor.value = newer.value.pop() ?? null;
}
async function recheck(): Promise<void> {
  await view.recheck();
  await refresh();
}

const filtered = computed(
  () =>
    filters.value.principalRef !== "" ||
    filters.value.agentId !== null ||
    filters.value.from !== "" ||
    filters.value.to !== "",
);
const missing = computed(() =>
  missingSignals(view.caps.value, ["S2", "S3", "S4", "S7"]),
);
const missingIdentity = computed(() => missingSignals(view.caps.value, ["S2"]));
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <ViewHeader
      :eyebrow="`Observe · ${view.environment.slug}`"
      title="Conversations"
      description="Newest first. Open a conversation to see the timeline of its turns."
    />
    <EnvironmentGate
      :state="view.state.value"
      :caps="view.caps.value"
      :keys-href="view.keysHref"
      @check="recheck"
    >
      <UnavailableBanner
        v-if="missing.length > 0"
        class="mb-4"
        what="User, tool and omission columns"
        :missing="missing"
        testid="unavailable-conversation-columns"
      />
      <ConversationFilters
        v-model="filters"
        :agents="agents"
        :disabled="{ user: userDisabled }"
      />
      <p
        v-if="range.invalid"
        class="mb-3 text-sm text-destructive"
        data-testid="conversations-range-invalid"
      >
        The start date is after the end date: the dates are not applied.
      </p>
      <p
        v-if="error"
        class="rounded-lg border border-dashed border-destructive/50 p-10 text-center text-sm text-destructive"
        data-testid="conversations-error"
      >
        Could not load the conversations. Try again in a moment.
      </p>
      <ConversationsTable
        v-else-if="rows.length > 0"
        :rows="rows"
        :row-to="(r) => view.pathOf(`conversations/${r.id}`)"
      />
      <UnavailableBanner
        v-else-if="!filtered && missingIdentity.length > 0"
        what="Conversations"
        :missing="missingIdentity"
        testid="unavailable-conversations"
      />
      <p
        v-else-if="!filtered"
        class="rounded-lg border border-dashed border-border p-10 text-center text-sm text-muted-foreground"
        data-testid="conversations-none"
      >
        No conversations yet in this environment.
      </p>
      <p
        v-else
        class="rounded-lg border border-dashed border-border p-10 text-center text-sm text-muted-foreground"
        data-testid="conversations-no-match"
      >
        No conversation matches these filters.
      </p>
      <PaginationBar
        noun="conversations"
        :shown="rows.length"
        :has-newer="newer.length > 0"
        :has-older="nextCursor !== null"
        @newer="newerPage"
        @older="older"
      />
    </EnvironmentGate>
  </div>
</template>
