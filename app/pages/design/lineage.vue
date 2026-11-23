<script setup lang="ts">
/** Mockup (M12 T6): lineage marks per chunk, the C6 card and the `stale_context` omission. */
import { ChevronLeft, Database, FileSearch } from "@lucide/vue";
import KitSection from "@/components/app/KitSection.vue";
import LineageChunkList from "@/components/design/LineageChunkList.vue";
import C6Card from "@/components/views/C6Card.vue";
import LineageBadge from "@/components/views/LineageBadge.vue";
import UnavailableBanner from "@/components/views/UnavailableBanner.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Badge } from "@/components/ui/badge";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  C6_METRIC,
  C6_STATES,
  CONVERSATION_OMISSIONS,
  LINEAGE_CHUNKS,
  REASON_EXAMPLES,
  STALE_OMISSIONS,
  describeLineage,
  type C6State,
  type ItemLineage,
} from "@/design/lineage";

useHead({ title: "Lineage · design · ctxflow" });

const NAV = [
  { id: "chunks", label: "Chunk marks" },
  { id: "reasons", label: "States and reasons" },
  { id: "c6", label: "C6 card" },
  { id: "omissions", label: "Omission lists" },
] as const;

const counts = computed(() =>
  C6_STATES.map((s) => ({
    state: s,
    n: LINEAGE_CHUNKS.filter((c) => c.lineage.c6.state === s).length,
  })).filter((c) => c.n > 0),
);

/** Sentence of a reason, built on a bare lineage so the legend uses the same wording as the rows. */
function sentenceFor(state: C6State, reason: ItemLineage["c6"]["reason"]) {
  const base = LINEAGE_CHUNKS.find((c) => c.lineage.c6.reason === reason);
  if (base) return describeLineage(base.lineage);
  return describeLineage({
    t: "2026-11-22T09:46:41.200Z",
    c4: { validity: "unknown", reason: "never_observed", index: null },
    c6: {
      state,
      reason,
      servedVersion: "v1",
      servedHash: null,
      published: {
        version: null,
        hash: null,
        deleted: false,
        observedAt: "2026-11-22T09:50:12.000Z",
        since: null,
        pollIntervalS: null,
        level: "N2",
      },
      confidence: null,
      method: null,
      unlockedBy: null,
      evidenceIds: [],
    },
  });
}

const peak = 12;
const DOT: Record<C6State, string> = {
  current: "bg-success",
  stale: "bg-destructive",
  ambiguous: "bg-warning",
  unknown: "border border-dashed border-muted-foreground",
};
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
      eyebrow="M12 · design"
      title="Lineage and staleness"
      description="Was the context the agent used still the published one? Sample: the support agent answered a refund question from refunds-policy v1 while v2 was published."
    />
    <nav class="mb-2 flex flex-wrap gap-1.5" data-testid="lineage-nav">
      <a
        v-for="n in NAV"
        :key="n.id"
        :href="`#${n.id}`"
        class="rounded-md border border-border px-2.5 py-1 font-mono text-xs text-muted-foreground transition-colors hover:border-primary/50 hover:text-foreground"
        >{{ n.label }}</a
      >
    </nav>

    <KitSection title="Turn timeline · a mark per chunk">
      <div id="chunks" class="grid gap-8 lg:grid-cols-[minmax(0,1fr)_22rem]">
        <div>
          <div class="mb-3 flex flex-wrap items-center gap-2">
            <span
              class="flex size-6 items-center justify-center rounded-full bg-accent"
            >
              <Database
                class="size-3.5 text-accent-foreground"
                aria-hidden="true"
              />
            </span>
            <p class="text-sm font-medium">
              Retrieval
              <code class="font-mono text-xs text-muted-foreground"
                >search_knowledge_base</code
              >
            </p>
            <span class="text-xs text-muted-foreground"
              >Turn 4 · 09:46:41 UTC</span
            >
          </div>
          <p
            class="mb-3 flex flex-wrap items-center gap-2 text-sm"
            data-testid="lineage-summary"
          >
            <span class="text-muted-foreground">Source state of 7 chunks:</span>
            <span
              v-for="c in counts"
              :key="c.state"
              class="inline-flex items-center gap-1"
            >
              <strong class="tabular-nums">{{ c.n }}</strong>
              <span
                :class="['size-2 rounded-full', DOT[c.state]]"
                aria-hidden="true"
              />
              <span>{{ c.state }}</span>
            </span>
          </p>
          <LineageChunkList :chunks="LINEAGE_CHUNKS" />
          <p class="mt-3 max-w-2xl text-xs text-muted-foreground">
            The source state (C6) and the index validity (C4) are separate. The
            gift-cards chunk is not in the index and its source is deleted. The
            refunds-policy chunks are still in the index but stale: the index
            has not been refreshed yet.
          </p>
        </div>
        <aside
          class="lg:sticky lg:top-6 lg:self-start"
          data-testid="turn-omissions"
        >
          <h2
            class="mb-3 font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase"
          >
            Omissions in this turn
          </h2>
          <section class="flex flex-col gap-3" data-testid="omission-list">
            <div
              v-for="o in STALE_OMISSIONS"
              :key="o.subject"
              class="rounded-lg border border-border bg-card p-3"
              data-testid="omission-item"
              data-kind="stale_context"
            >
              <div class="flex flex-wrap items-center gap-2">
                <Badge variant="soft">Stale context</Badge>
                <code class="font-mono text-xs">{{ o.subject }}</code>
              </div>
              <p class="mt-2 text-[13px] leading-snug text-foreground">
                {{ o.reason }}
              </p>
              <div
                class="mt-2 flex flex-wrap items-center gap-x-2 gap-y-1 font-mono text-[11px] text-muted-foreground"
                data-testid="omission-evidence"
              >
                <FileSearch class="size-3.5" aria-hidden="true" />
                <Badge
                  variant="outline"
                  class="px-1.5 py-0 font-mono text-[10px]"
                  >{{ o.reasonCode }}</Badge
                >
                <span>tool_call #{{ o.toolCallId }}</span>
                <span>context_item #{{ o.contextItemId }}</span>
                <span>events {{ o.evidenceIds.join(", ") }}</span>
              </div>
            </div>
            <div
              class="rounded-lg border border-border bg-card p-3"
              data-testid="omission-item"
              data-kind="tool_failed"
            >
              <div class="flex flex-wrap items-center gap-2">
                <Badge variant="destructive">Tool failed</Badge>
                <code class="font-mono text-xs">issue_refund</code>
              </div>
              <p class="mt-2 text-[13px] text-muted-foreground">
                The tool call issue_refund ended with status error.
              </p>
            </div>
          </section>
          <p class="mt-3 text-xs text-muted-foreground">
            Only stale chunks raise the omission. Ambiguous and unknown chunks
            do not: we cannot say they were outdated.
          </p>
        </aside>
      </div>
    </KitSection>

    <KitSection title="Every state, every reason">
      <div id="reasons" class="overflow-hidden rounded-lg border border-border">
        <Table data-testid="lineage-reasons">
          <TableHeader>
            <TableRow>
              <TableHead>Mark</TableHead>
              <TableHead>What the row says</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-for="r in REASON_EXAMPLES" :key="r.reason">
              <TableCell class="align-top">
                <LineageBadge :state="r.state" :reason="r.reason" />
              </TableCell>
              <TableCell
                class="text-[13px] whitespace-normal text-muted-foreground"
                >{{ sentenceFor(r.state, r.reason) }}</TableCell
              >
            </TableRow>
          </TableBody>
        </Table>
      </div>
    </KitSection>

    <KitSection title="Usage · C6 card">
      <div
        id="c6"
        class="grid gap-x-4 gap-y-6 md:grid-cols-2 xl:grid-cols-4"
        data-testid="c6-variants"
      >
        <figure class="flex flex-col gap-2">
          <C6Card :metric="C6_METRIC.available" class="flex-1" />
          <figcaption class="text-xs text-muted-foreground">
            Available: every item has a verdict. Matches the spike (12 of 61).
          </figcaption>
        </figure>
        <figure class="flex flex-col gap-2">
          <C6Card :metric="C6_METRIC.partial" class="flex-1" />
          <figcaption class="text-xs text-muted-foreground">
            Partial: a rate over the known items, with coverage beside it.
          </figcaption>
        </figure>
        <figure class="flex flex-col gap-2">
          <C6Card :metric="C6_METRIC.noItemHash" class="flex-1" />
          <figcaption class="text-xs text-muted-foreground">
            Unavailable: all items unknown. Shows n/a, never 0 %.
          </figcaption>
        </figure>
        <figure class="flex flex-col gap-2">
          <C6Card :metric="C6_METRIC.noObserver" class="flex-1" />
          <figcaption class="text-xs text-muted-foreground">
            Unavailable: no source observer in the environment.
          </figcaption>
        </figure>
      </div>
    </KitSection>

    <KitSection title="Omission lists · stale_context">
      <div id="omissions" class="flex flex-col gap-8">
        <section data-testid="usage-omissions">
          <h2 class="mb-3 text-sm font-medium">Omissions by kind (Usage)</h2>
          <ul
            class="flex flex-col divide-y divide-border rounded-lg border border-border bg-card"
          >
            <li
              class="grid gap-x-6 gap-y-1 p-4 md:grid-cols-[minmax(0,1fr)_16rem]"
              data-testid="omission-kind"
              data-kind="stale_context"
              data-status="available"
            >
              <div>
                <div class="flex items-center gap-2 text-sm font-medium">
                  Stale context
                  <Badge variant="soft" data-testid="omission-count">12</Badge>
                </div>
                <p
                  class="mt-1 max-w-2xl text-xs leading-relaxed text-muted-foreground"
                >
                  A retrieved chunk came from a source that had already changed
                  or been deleted when the agent used it.
                </p>
              </div>
              <div class="self-center">
                <div
                  class="h-1.5 overflow-hidden rounded-full bg-muted"
                  aria-hidden="true"
                >
                  <div
                    class="h-full rounded-full bg-primary"
                    :style="{ width: `${(12 / peak) * 100}%` }"
                  />
                </div>
              </div>
            </li>
            <li
              class="grid gap-x-6 gap-y-1 p-4 md:grid-cols-[minmax(0,1fr)_16rem]"
              data-testid="omission-kind"
              data-kind="stale_context"
              data-status="unavailable"
            >
              <div class="flex items-center gap-2 text-sm font-medium">
                Stale context
                <span class="text-xs font-normal text-muted-foreground"
                  >(environment without a source observer)</span
                >
              </div>
              <UnavailableBanner
                compact
                what="This kind"
                reason="Needs the source observer at level N2. No item has a known state, so a 0 would mean nothing."
                testid="omission-kind-unavailable"
              />
            </li>
          </ul>
        </section>

        <section data-testid="lineage-conversations">
          <h2 class="mb-3 text-sm font-medium">
            Conversation list · omissions column
          </h2>
          <div class="overflow-hidden rounded-lg border border-border">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Conversation</TableHead>
                  <TableHead class="text-right">Turns</TableHead>
                  <TableHead class="text-right">Omissions</TableHead>
                  <TableHead>Of which stale context</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                <TableRow v-for="r in CONVERSATION_OMISSIONS" :key="r.key">
                  <TableCell class="font-mono text-xs">{{ r.key }}</TableCell>
                  <TableCell class="text-right tabular-nums">{{
                    r.turns
                  }}</TableCell>
                  <TableCell class="text-right">
                    <Badge variant="soft">{{ r.other + (r.stale ?? 0) }}</Badge>
                  </TableCell>
                  <TableCell>
                    <span
                      v-if="r.stale !== null"
                      class="tabular-nums"
                      data-testid="cell-stale"
                      >{{ r.stale }}</span
                    >
                    <span
                      v-else
                      class="text-xs text-muted-foreground"
                      title="Needs the source observer at level N2"
                      data-testid="cell-stale-na"
                      >n/a · needs source observer N2</span
                    >
                  </TableCell>
                </TableRow>
              </TableBody>
            </Table>
          </div>
        </section>
      </div>
    </KitSection>
  </div>
</template>
