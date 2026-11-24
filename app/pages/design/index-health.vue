<script setup lang="ts">
/** Mockup (M13 T1): Index view, the health of the index the agents retrieve from. */
import DataViewPage from "@/components/design/DataViewPage.vue";
import IndexHealthMock from "@/components/design/IndexHealthMock.vue";
import Scenario from "@/components/design/Scenario.vue";
import { EMPTY, FULL, N1, NO_S9 } from "@/design/index-health";

useHead({ title: "Index health · design · ctxflow" });

const SCENARIOS = [
  { id: "full", label: "Available" },
  { id: "n1", label: "N1: partial and n/a" },
  { id: "no-s9", label: "No S9: n/a" },
  { id: "empty", label: "Empty" },
] as const;
</script>

<template>
  <DataViewPage
    title="Index health"
    description="Is the index the agents retrieve from complete, stable and up to date with its sources? Figures come from the index and source observers (S9, S10)."
    notes-title="Proposed contract for shared/data-views.ts · index-health"
    :scenarios="SCENARIOS"
  >
    <template #notes>
      <h3>Endpoint</h3>
      <p>
        <code
          >GET
          /api/environments/:environmentId/data/index-health?from&amp;to</code
        >
        (proposal 1). Types in <code>app/design/data-views.ts</code> and
        <code>app/design/index-health.ts</code>.
      </p>
      <h3>Response</h3>
      <ul>
        <li>
          <code>environmentId</code>, <code>asOf</code> (instant of the "now"
          figures: <code>to</code> or the query time), <code>range</code> (the
          range applied: <code>from</code>, <code>to</code>,
          <code>defaulted</code>, <code>label</code>).
        </li>
        <li>
          <code>coverage.indexes[]</code>: <code>indexName</code>,
          <code>level</code> (N1|N2), <code>liveChunks</code>,
          <code>coverage: Figure&lt;Ratio&gt;</code>;
          <code>coverage.total: Figure&lt;Ratio&gt;</code>.
        </li>
        <li>
          <code
            >idStability: Figure&lt;{ idMode, stability: Figure&lt;Ratio&gt;
            }[]&gt;</code
          >
          (an outer status for S9, an inner one per <code>id_mode</code>).
        </li>
        <li>
          <code>daily: Figure&lt;{ range, peak, days[] }&gt;</code>; a day has
          <code>inserts</code>, <code>updates</code>, <code>deletes</code>,
          <code>baselines</code>. Without <code>from/to</code> the range is the
          last 30 days and <code>defaulted</code> is true.
        </li>
        <li>
          <code
            >lag: Figure&lt;{ medianS, p95S, maxS, measured, pending: { count,
            oldestAgeS }, uncertaintyS }&gt;</code
          >.
        </li>
      </ul>
      <h3>Statuses</h3>
      <ul>
        <li>
          <code>Figure&lt;T&gt;</code> = <code>available</code> (value) |
          <code>partial</code> (value + <code>reason</code>) |
          <code>unavailable</code> (<code>value: null</code>,
          <code>reason</code>, <code>unlockedBy</code>, <code>docsPath</code>).
          New field vs today: <code>docsPath</code> (proposal 13).
          <code>unlockedBy: null</code> on an <code>unavailable</code> figure
          means "nothing to unlock, there is just no data" (no live chunks, no
          re-ingestion in the range).
        </li>
        <li>
          <strong>partial</strong>: ID stability at N1 (no
          <code>text_hash</code>, a text change with the same version is not
          seen).
        </li>
        <li>
          <strong>unavailable</strong>: everything without S9; stability per
          <code>id_mode</code> with no re-ingestion of an unchanged version
          ("never 0 % or 100 %"); lag at N1 ("needs N2"), no approximation.
        </li>
        <li>
          Rendering rule: the API gives ratios and counts; the UI only formats
          (<code>formatRatio</code>, <code>formatSeconds</code>) and scales the
          bars with <code>peak</code>.
        </li>
      </ul>
    </template>
    <Scenario
      id="full"
      title="Available"
      note="S9 and S10 at N2, two indexes, 3 changes still pending."
    >
      <IndexHealthMock :data="FULL" />
    </Scenario>
    <Scenario
      id="n1"
      title="N1 index"
      note="Observed by version only: stability is partial or has nothing to compare, lag is n/a (needs N2)."
    >
      <IndexHealthMock :data="N1" />
    </Scenario>
    <Scenario
      id="no-s9"
      title="Not available"
      note="Environment without the index observer: every figure is n/a with the unlock, no zeros."
    >
      <IndexHealthMock :data="NO_S9" />
    </Scenario>
    <Scenario
      id="empty"
      title="Empty"
      note="S9 is present, the chosen range has no event."
    >
      <IndexHealthMock :data="EMPTY" />
    </Scenario>
  </DataViewPage>
</template>
