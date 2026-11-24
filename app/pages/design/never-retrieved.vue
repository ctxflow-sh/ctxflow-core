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
  { id: "zero-match", label: "0 % match: n/a" },
  { id: "no-signal", label: "No S4/S9: n/a" },
  { id: "empty", label: "Empty" },
] as const;
</script>

<template>
  <DataViewPage
    title="Consulted catalog"
    description="What the index holds that no agent retrieved in the range. The complement of the consulted catalog, in the same place."
    notes-title="Proposed contract for shared/data-views.ts · never-retrieved"
    :scenarios="SCENARIOS"
  >
    <template #notes>
      <h3>Endpoint</h3>
      <p>
        <code
          >GET
          /api/environments/:environmentId/data/never-retrieved?from&amp;to&amp;level=documents|chunks&amp;cursor&amp;limit</code
        >
        (proposals 1 and 8). Types in
        <code>app/design/never-retrieved.ts</code>.
      </p>
      <h3>Response</h3>
      <ul>
        <li>
          <code>environmentId</code>, <code>range</code>,
          <code>result: Figure&lt;NeverRetrievedContent&gt;</code>.
        </li>
        <li>
          <code>content.total</code> (<code>Ratio</code>: never retrieved over
          live chunks), <code>content.guard</code>
          (<code>matchRate</code>: retrieved ids found in the index;
          <code>s4Coverage</code>), <code>content.page</code> (
          <code>level</code> + <code>items</code> + <code>nextCursor</code>).
        </li>
        <li>
          documents: <code>sourceId</code> (null = "unknown source"),
          <code>indexName</code>, <code>liveChunks</code>,
          <code>neverRetrievedChunks</code>, <code>inIndexSince</code>. chunks:
          <code>chunkId</code>, <code>indexName</code>, <code>sourceId</code>,
          <code>version</code>, <code>inIndexSince</code>. Ids, versions and
          counts only.
        </li>
      </ul>
      <h3>Statuses (the guard against a false 0)</h3>
      <ul>
        <li>
          <strong>unavailable</strong> when there are retrievals and the match
          rate is 0 % (the retriever does not return the <code>chunk_id</code>),
          or without S4 / S9. Value <code>null</code>, never a list of
          "everything".
        </li>
        <li>
          <strong>partial</strong> when the match rate or the S4 coverage is
          below 100 %: the list is shown with both numbers.
        </li>
        <li>
          <strong>available + empty list</strong> is a real, known zero ("every
          live chunk was retrieved").
        </li>
      </ul>
      <h3>Placement</h3>
      <p>
        A tab of Catalog ("Consulted" | "Never retrieved") with a
        documents/chunks switch, not a navigation entry. The mock shows the tab
        strip above the figure.
      </p>
    </template>
    <Scenario
      id="documents"
      title="Available · documents"
      note="Every retrieved id matches the index; the unknown-source row has its own place."
    >
      <NeverRetrievedMock :data="AVAILABLE_DOCS" />
    </Scenario>
    <Scenario
      id="chunks"
      title="Available · chunks"
      note="Same response at level chunks."
    >
      <NeverRetrievedMock :data="AVAILABLE_CHUNKS" />
    </Scenario>
    <Scenario
      id="partial"
      title="Partial"
      note="Match rate 94 %, S4 coverage 85 %: both shown next to the figure."
    >
      <NeverRetrievedMock :data="PARTIAL" />
    </Scenario>
    <Scenario
      id="zero-match"
      title="Not available · 0 % match"
      note="The guard: ids retrieved never equal chunk ids, so the figure is n/a, not 100 %."
    >
      <NeverRetrievedMock :data="ZERO_MATCH" />
    </Scenario>
    <Scenario
      id="no-signal"
      title="Not available · no S4 or S9"
      note="Environment without retrieval ids or without the index observer."
    >
      <NeverRetrievedMock :data="NO_SIGNAL" />
    </Scenario>
    <Scenario
      id="empty"
      title="Empty"
      note="A known zero: all live chunks were retrieved."
    >
      <NeverRetrievedMock :data="ALL_RETRIEVED" />
    </Scenario>
  </DataViewPage>
</template>
