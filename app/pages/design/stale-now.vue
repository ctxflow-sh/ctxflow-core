<script setup lang="ts">
/** Mockup (R4 H9): a stale chunk shows the version and hash its source has now. */
import { ChevronLeft } from "@lucide/vue";
import DesignNotes from "@/components/design/DesignNotes.vue";
import KitSection from "@/components/app/KitSection.vue";
import LatestChunkRow from "@/components/views/LatestChunkRow.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { CHUNKS_WITH_LATEST, CONTRACT_SNIPPET } from "@/design/stale-now";

useHead({ title: "Stale and current · design · ctxflow" });

const CASES = [
  {
    ref: "kb/refunds-policy#c4",
    text: "Stale and the source did not move again: served v1, v2 is the version now.",
  },
  {
    ref: "kb/refunds-policy#c3",
    text: "Stale and the source moved twice: the version at the retrieval (v2) sits between served (v1) and now (v3), so the reader sees why it was stale and what to read today.",
  },
  {
    ref: "kb/gift-cards#c1",
    text: "Source deleted: 'now deleted' with the time of the deletion.",
  },
  {
    ref: "kb/shipping-times#c1",
    text: "Current at the retrieval, changed after it. The mark stays 'current'; the line is neutral and says so. Staleness is always judged at t.",
  },
  {
    ref: "kb/returns-window#c2",
    text: "Ambiguous: the line gives both states without taking a side.",
  },
  {
    ref: "kb/invoices-faq#c1",
    text: "Level N1: the version is known, the hash is not. Never an invented hash.",
  },
  {
    ref: "chunk-7f3a09",
    text: "No source id: no line at all (there is no source to look up).",
  },
] as const;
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
      eyebrow="R4 · H9 · design"
      title="Stale chunk: what is current now"
      description="Next to a stale mark, the reader sees the version and hash that the source has today, or that it was deleted, without opening the evidence."
    />

    <DesignNotes title="Design notes · proposed contract and rules">
      <h3>Contract addition (<code>shared/lineage.ts</code>)</h3>
      <pre data-testid="contract-snippet">{{ CONTRACT_SNIPPET }}</pre>
      <ul>
        <li>
          Today <code>ItemLineage.published</code> is the source at
          <code>t</code>. The page cannot say "now" without a new field.
        </li>
        <li>
          <code>latest = null</code> means "never observed" and the page says
          so; it never shows the served version as the current one.
        </li>
        <li>
          The line shows only when the source moved (hash differs; by version
          when a hash is missing). A current and unchanged chunk shows nothing:
          no noise.
        </li>
        <li>
          Staleness is not redefined. C6 stays "at t". The line is context, so a
          chunk that was current and changed later keeps its mark.
        </li>
        <li>
          Also add a row "Now" to the Evidence panel, and optionally
          <code>latestVersion</code> to the <code>stale_context</code>
          omission so the lists can say "served v1, now v3". The current reason
          text already names the version published at t.
        </li>
        <li>
          Read cost: one lateral join per distinct source of the turn, not per
          chunk. Cache per read; the value changes only when the observer sees a
          new event.
        </li>
      </ul>
    </DesignNotes>

    <KitSection title="Turn timeline · retrieval with the proposed line">
      <div class="grid gap-8 lg:grid-cols-[minmax(0,1fr)_20rem]">
        <ol
          class="flex flex-col divide-y divide-border rounded-lg border border-border"
          data-testid="stale-now-chunks"
        >
          <LatestChunkRow
            v-for="c in CHUNKS_WITH_LATEST"
            :key="c.ref"
            :item="c"
          />
        </ol>
        <aside class="lg:sticky lg:top-6 lg:self-start">
          <h2
            class="mb-3 font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase"
          >
            How each row reads
          </h2>
          <ul class="flex flex-col gap-3" data-testid="stale-now-cases">
            <li
              v-for="c in CASES"
              :key="c.ref"
              class="rounded-lg border border-border bg-card p-3 text-[13px]"
            >
              <code class="font-mono text-xs">{{ c.ref }}</code>
              <p class="mt-1 text-muted-foreground">{{ c.text }}</p>
            </li>
          </ul>
        </aside>
      </div>
    </KitSection>
  </div>
</template>
