<script setup lang="ts">
/** Mockup (M13 T1): Sources view, the freshness of each source against the index. */
import DataViewPage from "@/components/design/DataViewPage.vue";
import Scenario from "@/components/design/Scenario.vue";
import SourceFreshnessView from "@/components/views/SourceFreshness.vue";
import { EMPTY, FULL, NO_S10, NO_S9 } from "@/design/sources";

useHead({ title: "Sources · design · ctxflow" });

const SCENARIOS = [
  { id: "full", label: "Available" },
  { id: "no-s9", label: "No S9" },
  { id: "no-s10", label: "No S10" },
  { id: "empty", label: "Empty" },
] as const;
</script>

<template>
  <DataViewPage
    title="Sources"
    notes-title="Proposed contract for shared/data-views.ts · sources"
    :scenarios="SCENARIOS"
  >
    <template #notes>
      <ul>
        <li>
          <code
            >GET
            /api/environments/:environmentId/data/sources?from&amp;to&amp;cursor&amp;limit</code
          >
          (proposals 1 and 7). Types: <code>app/design/sources.ts</code>.
        </li>
        <li>
          <code>totals</code> (4 <code>Figure&lt;number&gt;</code>, over all
          sources) and <code>items[]</code> (version, hash, level, op,
          <code>lastChangedAt</code>, <code>liveChunks</code>,
          <code>indexUpToDate</code>, <code>deletedStillIndexed</code>).
        </li>
        <li>
          <strong>n/a per cell</strong>: N1 row "index current" (needs N2);
          without S9 the index columns and two totals.
          <strong>n/a whole view</strong>: no S10, <code>items: []</code>.
          <strong>empty</strong>: real zeros.
        </li>
        <li>
          Order set by the server: deleted with chunks, index behind, last
          change.
        </li>
      </ul>
    </template>
    <Scenario id="full" title="Available" note="Page 1: N2 and N1 rows.">
      <SourceFreshnessView :data="FULL" />
    </Scenario>
    <Scenario id="no-s9" title="Source observer only" note="No index observer.">
      <SourceFreshnessView :data="NO_S9" />
    </Scenario>
    <Scenario id="no-s10" title="Not available" note="No source observer.">
      <SourceFreshnessView :data="NO_S10" />
    </Scenario>
    <Scenario id="empty" title="Empty" note="No source reported.">
      <SourceFreshnessView :data="EMPTY" />
    </Scenario>
  </DataViewPage>
</template>
