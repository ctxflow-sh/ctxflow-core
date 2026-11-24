<script setup lang="ts">
/** Mockup (M13 T1): "Never retrieved", a tab of Catalog: what the index holds and nobody uses. */
import DataViewPage from "@/components/design/DataViewPage.vue";
import NeverRetrievedMock from "@/components/design/NeverRetrievedMock.vue";
import Scenario from "@/components/design/Scenario.vue";
import {
  ALL_RETRIEVED,
  AVAILABLE_CHUNKS,
  AVAILABLE_DOCS,
  NO_SIGNAL,
  PARTIAL,
  ZERO_MATCH,
} from "@/design/never-retrieved";

useHead({ title: "Never retrieved · design · ctxflow" });

const SCENARIOS = [
  { id: "documents", label: "Documents" },
  { id: "chunks", label: "Chunks" },
  { id: "partial", label: "Partial" },
  { id: "zero-match", label: "0 % match" },
  { id: "no-signal", label: "No S4/S9" },
  { id: "empty", label: "Empty" },
] as const;
</script>

<template>
  <DataViewPage
    title="Never retrieved"
    notes-title="Proposed contract for shared/data-views.ts · never-retrieved"
    :scenarios="SCENARIOS"
  >
    <template #notes>
      <ul>
        <li>
          <code
            >GET
            /api/environments/:environmentId/data/never-retrieved?from&amp;to&amp;level=documents|chunks&amp;cursor&amp;limit</code
          >
          (proposals 1 and 8). Types:
          <code>app/design/never-retrieved.ts</code>.
        </li>
        <li>
          <code>result: Figure&lt;{ total, guard, page }&gt;</code>;
          <code>guard</code> = <code>matchRate</code> + <code>s4Coverage</code>.
          Ids, versions and counts only.
        </li>
        <li>
          <strong>n/a</strong>: match rate 0 %, or no S4 / S9; never a list of
          "everything". <strong>partial</strong>: either rate below 100 %.
          <strong>empty list</strong>: a real, known zero.
        </li>
        <li>
          Placement: tab of Catalog ("Consulted" | "Never retrieved") with a
          documents/chunks switch.
        </li>
      </ul>
    </template>
    <Scenario
      id="documents"
      title="Available · documents"
      note="All ids match."
    >
      <NeverRetrievedMock :data="AVAILABLE_DOCS" />
    </Scenario>
    <Scenario id="chunks" title="Available · chunks" note="Level chunks.">
      <NeverRetrievedMock :data="AVAILABLE_CHUNKS" />
    </Scenario>
    <Scenario id="partial" title="Partial" note="Match 94 %, S4 85 %.">
      <NeverRetrievedMock :data="PARTIAL" />
    </Scenario>
    <Scenario
      id="zero-match"
      title="Not available · 0 % match"
      note="0 % match."
    >
      <NeverRetrievedMock :data="ZERO_MATCH" />
    </Scenario>
    <Scenario
      id="no-signal"
      title="Not available · no S4 or S9"
      note="No S4 or S9."
    >
      <NeverRetrievedMock :data="NO_SIGNAL" />
    </Scenario>
    <Scenario id="empty" title="Empty" note="Known zero.">
      <NeverRetrievedMock :data="ALL_RETRIEVED" />
    </Scenario>
  </DataViewPage>
</template>
