<script setup lang="ts">
/**
 * Mockup (UX pass, phase 1, M1 + M4 + M6): Usage on the M13 card pattern. Stale context first,
 * no codes on the labels, the "how far to trust" figures folded into the (i), omissions as
 * linked issue rows. Every count with a list behind it opens Conversations filtered.
 * The wrapper sets the proposed higher-contrast `--muted-foreground` (decision 3), mockup only.
 */
import type { RouteLocationRaw } from "vue-router";
import DesignNotes from "@/components/design/DesignNotes.vue";
import IssueRows from "@/components/design/ux/IssueRows.vue";
import MockupBar from "@/components/design/ux/MockupBar.vue";
import StateCard from "@/components/design/ux/StateCard.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Badge } from "@/components/ui/badge";
import type { MetricResult } from "#shared/metrics";
import {
  CONVERSATION_ROWS,
  UX_METRICS,
  UX_OMISSIONS,
  issueCountsOf,
  uxMetric,
  type IssueSlug,
  type StateTone,
} from "@/design/ux-p1";
import { formatRatio } from "@/lib/format";

useHead({ title: "Usage · UX phase 1 · ctxflow" });

/** At or above this share a trace-quality figure is ok (green); below it needs attention (amber). */
const OK_FROM = 0.95;

const stale = uxMetric("C6");
const used = uxMetric("M8");
const scored = uxMetric("M8_SCORED");
const complete = uxMetric("M8_COMPLETE");
const affected = issueCountsOf(CONVERSATION_ROWS);

const toConversations = (issue: IssueSlug): RouteLocationRaw => ({
  path: "/design/ux-conversations",
  query: { issue },
});

const pct = (m: MetricResult): string => formatRatio(m.ratio) ?? "n/a";
const of = (m: MetricResult, unit: string): string =>
  `${m.numerator ?? "?"} of ${m.denominator ?? "?"} ${unit}`.trim();
const qualityTone = (m: MetricResult): StateTone =>
  m.ratio === null ? "neutral" : m.ratio >= OK_FROM ? "ok" : "attention";

const QUALITY = [
  { id: "M3", title: "Retrievals with IDs", unit: "calls" },
  { id: "M4", title: "Tool calls linked", unit: "calls" },
  { id: "M5", title: "Turns rebuilt", unit: "turns" },
] as const;
const quality = QUALITY.map((q) => ({ ...q, metric: uxMetric(q.id) }));
</script>

<template>
  <div
    class="mx-auto max-w-6xl pb-16 [--muted-foreground:#4b545d] dark:[--muted-foreground:#b4bac3]"
    data-proposed-token="muted-foreground"
  >
    <MockupBar :states="[{ label: 'full', to: {}, current: true }]" />

    <ViewHeader eyebrow="Observe · Production" title="Usage">
      <Badge variant="outline" data-testid="usage-range">11–18 Nov</Badge>
      <Badge variant="outline">All agents</Badge>
    </ViewHeader>

    <div class="grid gap-4 lg:grid-cols-3" data-testid="usage-grid">
      <div class="flex flex-col gap-4 lg:col-span-2">
        <div class="grid grid-cols-2 gap-3 sm:gap-4">
          <StateCard
            title="Stale context"
            :value="pct(stale)"
            :tone="(stale.numerator ?? 0) > 0 ? 'attention' : 'ok'"
            :sub="of(stale, 'chunks')"
            :to="toConversations('stale')"
            :ratio="stale.ratio ?? 0"
            testid="card-stale"
          >
            <template #info>
              <p>
                Chunks whose source had changed or was deleted when the agent
                got them, over chunks with a known source state.
              </p>
              <dl
                v-if="stale.coverage"
                class="grid grid-cols-[1fr_auto] gap-x-4 gap-y-0.5 text-muted-foreground tabular-nums"
              >
                <dt>Known state</dt>
                <dd>
                  {{ stale.coverage.known }} of {{ stale.coverage.total }}
                </dd>
                <dt>Ambiguous</dt>
                <dd>{{ stale.coverage.ambiguous }}</dd>
                <dt>Sources checked</dt>
                <dd>
                  {{ stale.coverage.sources.known }} of
                  {{ stale.coverage.sources.retrieved }}
                </dd>
              </dl>
              <p class="text-xs text-muted-foreground">
                Code <code class="font-mono">C6</code>, observer level
                <code class="font-mono">N2</code>.
              </p>
            </template>
          </StateCard>
          <StateCard
            title="Context used"
            :value="pct(used)"
            tone="neutral"
            :sub="of(used, 'chunks')"
            :to="{ path: '/design/catalog' }"
            :ratio="used.ratio ?? 0"
            testid="card-used"
          >
            <template #info>
              <p>
                Retrieved chunks whose text shows up in the answer. A hint, not
                proof: the method's precision is unknown.
              </p>
              <p class="font-medium">How far to trust it</p>
              <dl
                class="grid grid-cols-[1fr_auto] gap-x-4 gap-y-0.5 text-muted-foreground tabular-nums"
              >
                <dt>Chunks scored</dt>
                <dd>{{ of(scored, "") }}</dd>
                <dt>Turns fully assessed</dt>
                <dd>{{ of(complete, "") }}</dd>
                <dt>Scores with no chunk</dt>
                <dd>
                  {{ UX_METRICS.unlinkedAssessments?.numerator ?? "n/a" }}
                </dd>
              </dl>
              <p class="text-xs text-muted-foreground">
                Code <code class="font-mono">M8</code>, method
                <code class="font-mono">lexical-overlap-v1</code>.
              </p>
            </template>
          </StateCard>
        </div>
        <IssueRows
          :summary="UX_OMISSIONS"
          :affected="affected"
          :conversations="CONVERSATION_ROWS.length"
          :link-to="toConversations"
        />
      </div>

      <section class="flex flex-col gap-3" data-testid="trace-quality">
        <h2
          class="font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase"
        >
          Trace quality
        </h2>
        <StateCard
          v-for="q in quality"
          :key="q.id"
          size="sm"
          :title="q.title"
          :value="pct(q.metric)"
          :tone="qualityTone(q.metric)"
          :sub="of(q.metric, q.unit)"
          :ratio="q.metric.ratio ?? 0"
          :testid="`card-${q.id.toLowerCase()}`"
        >
          <template #info>
            <p>{{ q.metric.definition }}</p>
            <p class="text-xs text-muted-foreground">
              Code <code class="font-mono">{{ q.id }}</code>. Green from
              {{ OK_FROM * 100 }} %.
            </p>
          </template>
        </StateCard>
      </section>
    </div>

    <DesignNotes
      title="Design notes · phase 1"
      class="mt-10"
      data-mockup-chrome
    >
      <h3>What moved</h3>
      <ul>
        <li>
          Stale context first; its count opens Conversations
          <code>?issue=stale</code>. Coverage (known, ambiguous, sources, N1/N2)
          moved into its (i).
        </li>
        <li>
          The three "how far to trust" cards (M8_SCORED, M8_COMPLETE, unlinked)
          folded into the (i) of "Context used"; its count opens Documents
          (per-document used counts).
        </li>
        <li>
          M3, M4, M5 became "Trace quality": green at ≥ 95 %, amber below. No
          list behind them yet, so no link.
        </li>
        <li>
          Omissions → Issues rows. The total counts stale + missing retrieval +
          failed tool; Unused context is grey and outside the total.
        </li>
        <li>No API change for this page: same metrics and omission summary.</li>
      </ul>
    </DesignNotes>
  </div>
</template>
