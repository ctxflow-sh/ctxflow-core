<script setup lang="ts">
/** Mockup (M13 T1): Index view, the health of the index the agents retrieve from. */
import DataViewPage from "@/components/design/DataViewPage.vue";
import IndexHealthMock from "@/components/design/IndexHealthMock.vue";
import Scenario from "@/components/design/Scenario.vue";
import { EMPTY, FULL, N1, NO_S9 } from "@/design/index-health";

useHead({ title: "Index health · design · ctxflow" });

const SCENARIOS = [
  { id: "full", label: "Available" },
  { id: "n1", label: "N1" },
  { id: "no-s9", label: "No S9" },
  { id: "empty", label: "Empty" },
] as const;
</script>

<template>
  <DataViewPage
    title="Index health"
    notes-title="Proposed contract for shared/data-views.ts · index-health"
    :scenarios="SCENARIOS"
  >
    <template #notes>
      <ul>
        <li>
          <code
            >GET
            /api/environments/:environmentId/data/index-health?from&amp;to</code
          >
          (proposal 1). Types: <code>app/design/index-health.ts</code>.
        </li>
        <li>
          <code>coverage.indexes[]</code> + <code>coverage.total</code>,
          <code>idStability</code>, <code>daily</code> (<code>peak</code>,
          <code>days[]</code>; the UI draws the total per day),
          <code>lag</code>; all <code>Figure&lt;T&gt;</code>.
        </li>
        <li>
          <code>docsPath</code> is new on <code>Figure</code> (proposal 13);
          <code>unlockedBy: null</code> = no data, nothing to unlock.
        </li>
        <li>
          <strong>partial</strong>: stability at N1. <strong>n/a</strong>: no
          S9; stability without re-ingestion; lag at N1.
        </li>
        <li>
          Explanations (definition, reason, unlock, guide) sit behind the (i)
          popover.
        </li>
      </ul>
    </template>
    <Scenario id="full" title="Available" note="S9 and S10 at N2.">
      <IndexHealthMock :data="FULL" />
    </Scenario>
    <Scenario id="n1" title="N1 index" note="Version only: partial and n/a.">
      <IndexHealthMock :data="N1" />
    </Scenario>
    <Scenario id="no-s9" title="Not available" note="No index observer.">
      <IndexHealthMock :data="NO_S9" />
    </Scenario>
    <Scenario id="empty" title="Empty" note="No event in range.">
      <IndexHealthMock :data="EMPTY" />
    </Scenario>
  </DataViewPage>
</template>
