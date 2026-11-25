<script setup lang="ts">
/**
 * Mockup (UX pass, phase 2, M2 + M3): the turn as one row per chunk and per tool call, the
 * detail in expandable rows, no omission column, a one-line summary, a human title, and the
 * conversation header with state dots on the turn tabs. `?turn=` picks the turn (1-4), `?open=`
 * a chunk ref and `?call=` a call id to open on load. The wrapper sets the higher-contrast
 * `--muted-foreground` approved in phase 1, mockup only.
 */
import { ChevronLeft } from "@lucide/vue";
import AnswerLine from "@/components/design/ux/AnswerLine.vue";
import CallRows from "@/components/design/ux/CallRows.vue";
import ChunkRows from "@/components/design/ux/ChunkRows.vue";
import ConversationHeader from "@/components/design/ux/ConversationHeader.vue";
import MockupBar from "@/components/design/ux/MockupBar.vue";
import TurnNav from "@/components/design/ux/TurnNav.vue";
import DesignNotes from "@/components/design/DesignNotes.vue";
import { ISSUES, TONE_TEXT } from "@/design/ux-p1";
import {
  UX_CONVERSATION,
  UX_TABS,
  UX_TURNS,
  type TurnTab,
} from "@/design/ux-p2";
import { callRows, formatMs, summaryOf } from "@/design/ux-turn";
import { formatDateTime } from "@/lib/format";

const route = useRoute();
const param = useQueryParam();

const turn = computed(
  () => UX_TURNS.find((t) => String(t.seq) === param("turn")) ?? UX_TURNS[0],
);
const calls = computed(() => (turn.value ? callRows(turn.value) : []));
const retrievals = computed(() => calls.value.filter((c) => c.retrieval));
const tools = computed(() => calls.value.filter((c) => !c.retrieval));
const summary = computed(() =>
  turn.value ? summaryOf(turn.value, calls.value) : [],
);
const openCall = computed(() => Number(param("call")) || null);

const title = computed(() => {
  const t = turn.value;
  if (!t) return "Turn";
  return [
    `Turn ${t.seq ?? t.id}`,
    t.principalRef,
    t.startedAt ? formatDateTime(t.startedAt) : null,
  ]
    .filter((p) => p !== null)
    .join(" · ");
});
useHead({ title: () => `${title.value} · UX phase 2 · ctxflow` });

const turnTo = (tab: TurnTab): { query: { turn: string } } => ({
  query: { turn: String(tab.seq ?? tab.id) },
});

const STATES = computed(() => {
  const q = route.query;
  return [
    { label: "stale", query: { turn: "1" } },
    { label: "healthy", query: { turn: "2" } },
    { label: "failed tool", query: { turn: "3" } },
    { label: "no retrieval", query: { turn: "4" } },
    {
      label: "chunk open",
      query: { turn: "1", open: "4af942b0-2a2b-5404-a027-cd984a77fda4" },
    },
    { label: "tool open", query: { turn: "3", call: "32" } },
  ].map((s) => ({
    label: s.label,
    to: { query: s.query },
    current:
      JSON.stringify(Object.entries(s.query).sort()) ===
      JSON.stringify(
        Object.entries(Object.keys(q).length === 0 ? { turn: "1" } : q).sort(),
      ),
  }));
});
</script>

<template>
  <div
    class="mx-auto max-w-5xl pb-16 [--muted-foreground:#4b545d] dark:[--muted-foreground:#b4bac3]"
    data-proposed-token="muted-foreground"
  >
    <MockupBar :states="STATES" :phase="2" />

    <NuxtLink
      to="/design/ux-conversations"
      class="mb-3 inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
      data-testid="back-to-conversations"
    >
      <ChevronLeft class="size-4" aria-hidden="true" /> Conversations
    </NuxtLink>

    <template v-if="turn">
      <ConversationHeader
        :user="UX_CONVERSATION.principalRef"
        :agent="UX_CONVERSATION.agent"
        :conversation-key="UX_CONVERSATION.key"
        :trace-id="turn.traceId"
        :turns="UX_TABS"
      />
      <TurnNav
        class="mt-3"
        :tabs="UX_TABS"
        :current-id="turn.id"
        :turn-to="turnTo"
      />

      <div :key="route.fullPath" class="mt-6 flex flex-col gap-6">
        <header>
          <h1
            class="text-2xl font-semibold tracking-[-0.02em]"
            data-testid="view-title"
          >
            {{ title }}
          </h1>
          <p class="mt-1 tabular-nums" data-testid="turn-summary">
            <template v-for="(p, i) in summary" :key="p.text"
              ><span v-if="i > 0" class="text-muted-foreground"> · </span
              ><span
                :class="
                  p.tone === 'neutral'
                    ? 'text-muted-foreground'
                    : ['font-medium', TONE_TEXT[p.tone]]
                "
                >{{ p.text }}</span
              ></template
            >
          </p>
        </header>

        <section aria-labelledby="turn-context" data-testid="turn-context">
          <h2
            id="turn-context"
            class="mb-2 flex flex-wrap items-baseline gap-x-2 text-sm font-medium"
          >
            Context
            <span
              v-for="r in retrievals"
              :key="r.id"
              class="font-normal text-muted-foreground tabular-nums"
              >· {{ r.name
              }}<span v-if="r.status === 'failed'" class="text-destructive">
                · Failed</span
              ><template v-if="r.durationMs !== null">
                · {{ formatMs(r.durationMs) }}</template
              ></span
            >
          </h2>
          <template v-if="retrievals.length > 0">
            <ChunkRows
              v-for="r in retrievals"
              :key="r.id"
              :rows="r.chunks"
              :default-open="param('open') || null"
              :provisional="
                turn.usage !== null &&
                turn.usage.assessments > 0 &&
                !turn.usage.complete
              "
            />
          </template>
          <p
            v-else
            class="flex items-center gap-2 rounded-lg border border-warning/40 bg-warning/5 px-3 py-2.5 text-sm sm:px-4"
            data-testid="no-retrieval"
          >
            <component
              :is="ISSUES['missing-retrieval'].icon"
              class="size-4 shrink-0 text-warning"
              aria-hidden="true"
            />
            <span>The agent answered without retrieving context.</span>
          </p>
        </section>

        <section
          v-if="tools.length > 0"
          aria-labelledby="turn-tools"
          data-testid="turn-tools"
        >
          <h2 id="turn-tools" class="mb-2 text-sm font-medium">Tools</h2>
          <CallRows :rows="tools" :default-open="openCall" />
        </section>

        <AnswerLine :turn="turn" />
      </div>
    </template>

    <DesignNotes
      title="Design notes · phase 2"
      class="mt-10"
      data-mockup-chrome
    >
      <h3>What moved where</h3>
      <ul>
        <li>
          The omission column is gone: stale and not used are on the chunk row,
          a failed tool on the tool row, no retrieval on the Context section.
        </li>
        <li>
          Reason sentence, served → now, index state, overlap, evidence ids and
          chunk id: in the expandable row. Trace and conversation ids: behind
          the fingerprint button of the header.
        </li>
        <li>
          Method, threshold, tokens in and model: in the (i) of the answer.
          "model unknown" and "no status (ok)" are not shown; status reads OK or
          Failed.
        </li>
      </ul>
      <h3>Contract (proposed)</h3>
      <ul>
        <li>
          <code>ToolCallView</code> gains <code>startedAt</code>,
          <code>endedAt</code> (row duration) and
          <code>statusMessage</code> (detail of a failed call).
        </li>
        <li>
          <code>TurnSummary</code> (the turns list of a conversation) gains
          <code
            >omissionsByKind: Record&lt;OmissionKind, number | null&gt;</code
          >
          for the tab dots and the header icons.
        </li>
        <li>
          The header needs no new endpoint: start, duration and turn count come
          from the turns list the tabs already load.
        </li>
      </ul>
      <h3>Keys</h3>
      <ul>
        <li>
          ← → (and k j) open the previous / next turn; ignored while typing.
        </li>
      </ul>
    </DesignNotes>
  </div>
</template>
