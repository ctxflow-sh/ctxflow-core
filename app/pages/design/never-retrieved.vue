<script setup lang="ts">
/** Mockup (M13 T1): "Never retrieved", a tab of Catalog: what the index holds and nobody uses. */
import DataViewPage from "@/components/design/DataViewPage.vue";
import Scenario from "@/components/design/Scenario.vue";
import CatalogTabs from "@/components/views/CatalogTabs.vue";
import NeverRetrievedView from "@/components/views/NeverRetrieved.vue";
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
    notes-title="Contract · never-retrieved"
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
          <code>shared/data-views.ts</code>; sample data in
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
      <NeverRetrievedView
        :data="AVAILABLE_DOCS"
        :level="AVAILABLE_DOCS.result.value?.page.level ?? 'documents'"
      >
        <template #tabs><CatalogTabs current="never-retrieved" /></template>
      </NeverRetrievedView>
    </Scenario>
    <Scenario id="chunks" title="Available · chunks" note="Level chunks.">
      <NeverRetrievedView
        :data="AVAILABLE_CHUNKS"
        :level="AVAILABLE_CHUNKS.result.value?.page.level ?? 'documents'"
      >
        <template #tabs><CatalogTabs current="never-retrieved" /></template>
      </NeverRetrievedView>
    </Scenario>
    <Scenario id="partial" title="Partial" note="Match 94 %, S4 85 %.">
      <NeverRetrievedView
        :data="PARTIAL"
        :level="PARTIAL.result.value?.page.level ?? 'documents'"
      >
        <template #tabs><CatalogTabs current="never-retrieved" /></template>
      </NeverRetrievedView>
    </Scenario>
    <Scenario
      id="zero-match"
      title="Not available · 0 % match"
      note="0 % match."
    >
      <NeverRetrievedView
        :data="ZERO_MATCH"
        :level="ZERO_MATCH.result.value?.page.level ?? 'documents'"
      >
        <template #tabs><CatalogTabs current="never-retrieved" /></template>
      </NeverRetrievedView>
    </Scenario>
    <Scenario
      id="no-signal"
      title="Not available · no S4 or S9"
      note="No S4 or S9."
    >
      <NeverRetrievedView
        :data="NO_SIGNAL"
        :level="NO_SIGNAL.result.value?.page.level ?? 'documents'"
      >
        <template #tabs><CatalogTabs current="never-retrieved" /></template>
      </NeverRetrievedView>
    </Scenario>
    <Scenario id="empty" title="Empty" note="Known zero.">
      <NeverRetrievedView
        :data="ALL_RETRIEVED"
        :level="ALL_RETRIEVED.result.value?.page.level ?? 'documents'"
      >
        <template #tabs><CatalogTabs current="never-retrieved" /></template>
      </NeverRetrievedView>
    </Scenario>
  </DataViewPage>
</template>
