<script setup lang="ts">
/**
 * C6 metric card: stale rate = stale / (current + stale), with the coverage apart. Never a fake
 * 0 %: without a rate it says "n/a" and which integration unlocks it.
 */
import { PlugZap } from "@lucide/vue";
import type { C6ReasonCode } from "#shared/lineage";
import type { MetricResult } from "#shared/metrics";
import { Badge } from "@/components/ui/badge";
import DocLinkedText from "@/components/views/DocLinkedText.vue";
import { formatRatio } from "@/lib/format";

const props = defineProps<{ metric: MetricResult }>();

/** Short label of the reasons that leave an item unknown; other codes show as they are. */
const REASON_LABEL: Partial<Record<C6ReasonCode, string>> = {
  no_source_id: "no source id declared",
  no_item_hash: "no item hash declared",
  hash_not_comparable: "hashes made with different keys",
  source_not_observed: "before the first observation",
  source_level_n1: "source read without a hash",
  no_source_signal: "no source reads",
};

/** Why an item is ambiguous (C6 `within_poll_window`, `resync_gap`, `multiple_*`). */
const AMBIGUOUS_HELP =
  "Ambiguous: the retrieval fell inside the uncertainty window of a change or a resync gap, or several sources or indexes disagree, so the source state cannot be told.";

const cov = computed(() => props.metric.coverage);
/** Reason code behind `metric.unlockedBy`: the most frequent unknown reason. */
const topUnknown = computed(() => cov.value?.unknown[0]?.reasonCode ?? null);
const unknownTotal = computed(() =>
  (cov.value?.unknown ?? []).reduce((n, u) => n + u.count, 0),
);
const segments = computed(() => {
  const c = cov.value;
  if (!c || c.total === 0) return [];
  return [
    { id: "known", n: c.known, cls: "bg-primary" },
    { id: "ambiguous", n: c.ambiguous, cls: "bg-warning" },
    { id: "unknown", n: unknownTotal.value, cls: "bg-muted-foreground/40" },
  ].filter((s) => s.n > 0);
});
const level = computed(() => {
  const by = cov.value?.knownByLevel;
  if (by?.N1 && by.N2) return "N1 and N2";
  return by?.N2 ? "N2" : "N1";
});
</script>

<template>
  <article
    class="flex flex-col rounded-lg border bg-card p-4"
    :class="
      metric.status === 'available'
        ? 'border-border'
        : 'border-dashed border-warning/50'
    "
    data-testid="metric-C6"
    :data-status="metric.status"
  >
    <div class="flex items-start justify-between gap-2">
      <h3 class="text-sm leading-snug font-medium">
        Items served from an outdated source
        <span
          class="ml-1 font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase"
          >C6</span
        >
      </h3>
      <Badge
        v-if="metric.status === 'partial'"
        variant="outline"
        class="border-warning/50 text-warning"
        data-testid="c6-partial"
        >partial</Badge
      >
    </div>

    <template v-if="metric.status !== 'unavailable' && metric.denominator">
      <p class="mt-4 flex items-baseline gap-2">
        <span
          class="text-3xl font-semibold tabular-nums"
          data-testid="metric-ratio"
          >{{ formatRatio(metric.ratio) }}</span
        >
        <span
          v-if="metric.status === 'partial'"
          class="text-xs text-muted-foreground"
          >of known items only</span
        >
      </p>
      <p
        class="mt-1 text-sm font-medium text-foreground tabular-nums"
        data-testid="metric-fraction"
      >
        {{ metric.numerator }} stale of {{ metric.denominator }} items with a
        known state
      </p>
      <div
        class="mt-3 h-1.5 overflow-hidden rounded-full bg-muted"
        aria-hidden="true"
      >
        <div
          class="h-full rounded-full bg-destructive/80"
          :style="{ width: `${(metric.ratio ?? 0) * 100}%` }"
        />
      </div>
    </template>
    <template v-else>
      <p class="mt-4 flex items-baseline gap-2">
        <span
          class="text-3xl font-semibold text-muted-foreground"
          data-testid="metric-na"
          >n/a</span
        >
      </p>
      <p
        class="mt-1 text-sm text-muted-foreground"
        data-testid="unavailable-reason"
      >
        <DocLinkedText :text="metric.reason ?? ''" :code="topUnknown" />
      </p>
    </template>

    <p
      v-if="metric.status === 'partial' && metric.reason"
      class="mt-2 text-xs text-muted-foreground"
    >
      <DocLinkedText :text="metric.reason" :code="topUnknown" />
    </p>

    <div
      v-if="metric.unlockedBy"
      class="mt-3 flex items-start gap-2 rounded-md bg-warning/5 p-2 text-xs"
      data-testid="c6-unlocked-by"
    >
      <PlugZap
        class="mt-0.5 size-3.5 shrink-0 text-warning"
        aria-hidden="true"
      />
      <span class="text-muted-foreground"
        >Needs
        <span class="text-foreground"
          ><DocLinkedText :text="metric.unlockedBy" :code="topUnknown" /></span
      ></span>
    </div>

    <section
      v-if="cov"
      class="mt-4 border-t border-border pt-3"
      data-testid="c6-coverage"
    >
      <h4
        class="mb-2 font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase"
      >
        Coverage
      </h4>
      <div
        class="flex h-2 gap-0.5 overflow-hidden rounded-full bg-muted"
        aria-hidden="true"
      >
        <div
          v-for="s in segments"
          :key="s.id"
          :class="s.cls"
          :style="{ width: `${(s.n / cov.total) * 100}%` }"
        />
      </div>
      <dl
        class="mt-2 grid grid-cols-[1fr_auto] gap-x-3 gap-y-1 text-xs tabular-nums"
      >
        <dt class="text-muted-foreground">Known (current or stale)</dt>
        <dd data-testid="c6-known">{{ cov.known }} of {{ cov.total }} items</dd>
        <dt
          class="text-muted-foreground"
          :title="AMBIGUOUS_HELP"
          data-testid="c6-ambiguous-label"
        >
          Ambiguous
        </dt>
        <dd data-testid="c6-ambiguous">{{ cov.ambiguous }}</dd>
        <dt class="text-muted-foreground">Unknown</dt>
        <dd data-testid="c6-unknown">{{ unknownTotal }}</dd>
        <template v-for="u in cov.unknown" :key="u.reasonCode">
          <dt class="pl-3 text-muted-foreground">
            {{ REASON_LABEL[u.reasonCode] ?? u.reasonCode }}
            <span class="font-mono text-[10px]">{{ u.reasonCode }}</span>
          </dt>
          <dd
            class="text-muted-foreground"
            data-testid="c6-unknown-reason"
            :data-reason="u.reasonCode"
          >
            {{ u.count }}
          </dd>
        </template>
        <dt class="text-muted-foreground">Known by level</dt>
        <dd>N1 {{ cov.knownByLevel.N1 }} · N2 {{ cov.knownByLevel.N2 }}</dd>
      </dl>
      <p class="mt-3 text-sm" data-testid="c6-sources">
        <strong
          >C6 on {{ cov.sources.known }} of
          {{ cov.sources.retrieved }} sources</strong
        ><template v-if="cov.sources.known > 0">, level {{ level }}</template>
      </p>
    </section>

    <p class="mt-4 text-xs leading-relaxed text-muted-foreground">
      Stale items over items whose source state is known. Ambiguous and unknown
      items are shown apart and never counted as current or stale. Ambiguous
      means the retrieval fell inside a poll window or a resync gap, or several
      sources or indexes disagree.
    </p>
  </article>
</template>
