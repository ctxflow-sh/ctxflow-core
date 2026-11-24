<script setup lang="ts">
/** Mockup (M13 T1): Sources view, the freshness of each source against the index. */
import DataViewPage from "@/components/design/DataViewPage.vue";
import Scenario from "@/components/design/Scenario.vue";
import SourcesMock from "@/components/design/SourcesMock.vue";
import { EMPTY, FULL, NO_S10, NO_S9 } from "@/design/sources";

useHead({ title: "Sources · design · ctxflow" });

const SCENARIOS = [
  { id: "full", label: "Available (N2 and N1 rows)" },
  { id: "no-s9", label: "No S9: index columns n/a" },
  { id: "no-s10", label: "No S10: n/a" },
  { id: "empty", label: "Empty" },
] as const;
</script>

<template>
  <DataViewPage
    title="Sources"
    description="Which sources changed, and does the index know? Deleted sources that still have chunks come first."
    notes-title="Proposed contract for shared/data-views.ts · sources"
    :scenarios="SCENARIOS"
  >
    <template #notes>
      <h3>Endpoint</h3>
      <p>
        <code
          >GET
          /api/environments/:environmentId/data/sources?from&amp;to&amp;cursor&amp;limit</code
        >
        (proposals 1 and 7). Types in <code>app/design/sources.ts</code>.
      </p>
      <h3>Response</h3>
      <ul>
        <li>
          <code>environmentId</code>, <code>range</code> (applied),
          <code>sort</code>, <code>nextCursor</code>.
        </li>
        <li>
          <code>totals</code>: <code>observed</code>,
          <code>changedInRange</code>, <code>deletedStillIndexed</code>,
          <code>indexBehind</code>, each a <code>Figure&lt;number&gt;</code>,
          computed over all sources, not over the page.
        </li>
        <li>
          <code>items[]</code> (one per <code>sourceName</code> +
          <code>sourceId</code>): <code>version</code>, <code>hash</code> (null
          at N1), <code>level</code>, <code>op</code>,
          <code>lastChangedAt</code> (null = only baselines),
          <code>firstObservedAt</code>,
          <code>liveChunks: Figure&lt;number&gt;</code>,
          <code>indexUpToDate: Figure&lt;boolean&gt;</code>,
          <code>deletedStillIndexed: Figure&lt;boolean&gt;</code>.
        </li>
      </ul>
      <h3>Statuses</h3>
      <ul>
        <li>
          <strong>unavailable per cell</strong>: N1 row, "index has current":
          <code>n/a · needs N2</code> (<code>unlockedBy</code> = source observer
          at N2). Without S9: <code>liveChunks</code>,
          <code>indexUpToDate</code>, <code>deletedStillIndexed</code> and two
          totals are unavailable; the source columns stay.
        </li>
        <li>
          <strong>unavailable whole view</strong>: no S10, totals unavailable,
          <code>items: []</code> (never "0 sources").
        </li>
        <li>
          <strong>empty</strong>: S10 present, no source yet: totals are real
          zeros (<code>available</code>), <code>items: []</code>.
        </li>
        <li>
          <strong>baseline row</strong>: <code>lastChangedAt: null</code>, the
          cell reads "first observed at ...".
        </li>
      </ul>
      <h3>Default ordering</h3>
      <p>
        Deleted with live chunks, then index behind, then
        <code>lastChangedAt</code> descending. The server sorts; the UI does
        not.
      </p>
    </template>
    <Scenario
      id="full"
      title="Available"
      note="Seven rows of page 1: two deleted with chunks, one behind, a baseline, two N1 rows."
    >
      <SourcesMock :data="FULL" />
    </Scenario>
    <Scenario
      id="no-s9"
      title="Source observer only"
      note="No index observer: the index columns are n/a, never 0 chunks."
    >
      <SourcesMock :data="NO_S9" />
    </Scenario>
    <Scenario
      id="no-s10"
      title="Not available"
      note="No source observer: totals and list are n/a with the unlock."
    >
      <SourcesMock :data="NO_S10" />
    </Scenario>
    <Scenario
      id="empty"
      title="Empty"
      note="S10 connected, no source reported yet."
    >
      <SourcesMock :data="EMPTY" />
    </Scenario>
  </DataViewPage>
</template>
