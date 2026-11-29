<script setup lang="ts">
/** Mockup (R4 H10): signals that do not apply. One quiet line per missing signal. */
import { callRows } from "@/lib/turn-view";
import { ChevronLeft } from "@lucide/vue";
import DesignNotes from "@/components/design/DesignNotes.vue";
import KitSection from "@/components/app/KitSection.vue";
import MissingSignalGroup from "@/components/views/MissingSignalGroup.vue";
import OmissionList from "@/components/views/OmissionList.vue";
import TurnTimeline from "@/components/views/TurnTimeline.vue";
import UsageOverview from "@/components/views/UsageOverview.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Badge } from "@/components/ui/badge";
import {
  HIDDEN_METRICS,
  RAG_CAPS,
  RAG_DELIVERED,
  RAG_METRICS,
  RAG_OMISSIONS,
  RAG_TURN,
  S3,
  S3_MISSING,
} from "@/design/signals-na";

useHead({ title: "Signals n/a · design · ctxflow" });

const ragCalls = callRows(RAG_TURN);
const todayMissing = {
  tools: S3_MISSING,
  retrieval: [],
  usage: [],
};
const turnUnavailable = RAG_OMISSIONS.kinds.filter(
  (k) => k.status === "unavailable",
);
</script>

<template>
  <div class="mx-auto max-w-6xl pb-16">
    <NuxtLink
      to="/design"
      class="mb-3 inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
      data-testid="back-to-design"
    >
      <ChevronLeft class="size-4" /> Design mockups
    </NuxtLink>
    <ViewHeader
      title="Signals that do not apply"
      info="A RAG agent without tools has no tool spans (S3). Today every item that needs S3 says so on its own. Proposed: one quiet line per missing signal and per surface."
    />

    <DesignNotes title="Design notes · the rule">
      <h3>Rule proposed</h3>
      <ul>
        <li>
          <strong>Group by missing signal, always.</strong> In one surface
          (usage, an omission list, a turn) every not-available item whose cause
          is the same signal becomes one line: "<em
            >Tool metrics: this agent reports no tool spans (S3) · 2 metrics
            hidden · show</em
          >". One line per signal, not per item.
        </li>
        <li>
          <strong>Default state depends on history</strong> (option A,
          recommended): collapsed when the signal was never seen in the scope (a
          property of this agent, not news); open, in warning tone, when it was
          seen before and stopped (<code>lastSeen != null</code>): that is a
          broken instrumentation, not noise. Option B: always collapsed. A loses
          nothing and keeps the alarm; B is simpler.
        </li>
        <li>
          <strong>Never hide that it is unavailable, never show 0.</strong> The
          line says "not available" with the cause and the count, the open list
          names every item with <code>n/a</code>, and the unlock text stays one
          click away. The API does not change: the items keep
          <code>status: "unavailable"</code>, <code>reason</code> and
          <code>unlockedBy</code>.
        </li>
        <li>
          <strong>Exception: when most of the view is unavailable</strong>
          (the existing "unavailable" state, an environment with only S1), keep
          the full banners: there the message is the page, not noise. Proposed
          threshold: group only when at least one item of the surface is
          available.
        </li>
        <li>
          <strong>No contract change.</strong> Capabilities already give
          <code>present</code>, <code>firstSeen</code> and
          <code>lastSeen</code>. One open point: they are per environment. "This
          agent reports no tool spans" needs the same per agent (<code
            >GET /capabilities?agentId=</code
          >), or the line must say "this environment".
        </li>
        <li>
          Implementation: one presentational component
          (<code>MissingSignalGroup</code>) fed by the same missing list the
          banners use today. The mockup renders the real components with the
          same data on the "Today" side.
        </li>
      </ul>
    </DesignNotes>

    <KitSection title="1 · Usage">
      <div class="flex flex-col gap-8" data-testid="na-usage">
        <div>
          <Badge variant="outline" class="mb-3">Today</Badge>
          <div
            class="rounded-lg border border-border p-4"
            data-testid="usage-today"
          >
            <UsageOverview
              :metrics="RAG_METRICS"
              :delivered="RAG_DELIVERED"
              :omissions="RAG_OMISSIONS"
              :issue-counts="null"
              :range="{}"
              conversations-path="/design/conversations"
              documents-path="/design/catalog"
            />
          </div>
        </div>
        <div>
          <Badge variant="soft" class="mb-3">Proposed</Badge>
          <div
            class="rounded-lg border border-primary/40 p-4"
            data-testid="usage-proposed"
          >
            <UsageOverview
              :metrics="RAG_METRICS"
              :delivered="RAG_DELIVERED"
              :omissions="RAG_OMISSIONS"
              :caps="RAG_CAPS"
              :issue-counts="null"
              :range="{}"
              conversations-path="/design/conversations"
              documents-path="/design/catalog"
            />
          </div>
        </div>
      </div>
    </KitSection>

    <KitSection title="2 · Turn timeline and its omissions">
      <div class="flex flex-col gap-8" data-testid="na-turn">
        <div>
          <Badge variant="outline" class="mb-3">Today</Badge>
          <div
            class="grid gap-8 rounded-lg border border-border p-4 lg:grid-cols-[minmax(0,1fr)_20rem]"
            data-testid="turn-today"
          >
            <TurnTimeline
              :turn="RAG_TURN"
              :calls="ragCalls"
              :missing="todayMissing"
            />
            <OmissionList
              :omissions="RAG_TURN.omissions"
              :unavailable="turnUnavailable"
            />
          </div>
        </div>
        <div>
          <Badge variant="soft" class="mb-3">Proposed</Badge>
          <div
            class="grid gap-8 rounded-lg border border-primary/40 p-4 lg:grid-cols-[minmax(0,1fr)_20rem]"
            data-testid="turn-proposed"
          >
            <TurnTimeline
              :turn="RAG_TURN"
              :calls="ragCalls"
              :missing="todayMissing"
            />
            <OmissionList
              :omissions="RAG_TURN.omissions"
              :unavailable="turnUnavailable"
              :caps="RAG_CAPS"
              :issue-counts="null"
              :range="{}"
              conversations-path="/design/conversations"
              documents-path="/design/catalog"
            />
          </div>
        </div>
      </div>
    </KitSection>

    <KitSection title="3 · When the group opens by itself">
      <div class="grid gap-6 lg:grid-cols-2" data-testid="na-variants">
        <figure class="flex flex-col gap-2">
          <MissingSignalGroup
            :signal="S3"
            title="Tool metrics"
            cause="this agent reports no tool spans"
            noun="metrics"
            :items="HIDDEN_METRICS"
            testid="group-never-seen"
          />
          <figcaption class="text-xs text-muted-foreground">
            Never seen in the scope: collapsed. A fact about the agent.
          </figcaption>
        </figure>
        <figure class="flex flex-col gap-2">
          <MissingSignalGroup
            :signal="S3"
            title="Tool metrics"
            cause="this agent stopped reporting tool spans"
            noun="metrics"
            :items="HIDDEN_METRICS"
            last-seen="2026-11-18T16:20:00.000Z"
            testid="group-regression"
          />
          <figcaption class="text-xs text-muted-foreground">
            Seen before, not now: open, in warning. Likely a broken
            instrumentation or a release that dropped the tool spans.
          </figcaption>
        </figure>
      </div>
    </KitSection>
  </div>
</template>
