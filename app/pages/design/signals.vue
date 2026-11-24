<script setup lang="ts">
/** Mockup (M13 T1): Signals page, what each signal is, whether it arrives and what it unlocks. */
import DataViewPage from "@/components/design/DataViewPage.vue";
import Scenario from "@/components/design/Scenario.vue";
import SignalCoverage from "@/components/views/SignalCoverage.vue";
import { NOTHING_YET, ONLY_S1, TYPICAL } from "@/design/signals";

useHead({ title: "Signals · design · ctxflow" });

const SCENARIOS = [
  { id: "typical", label: "Typical" },
  { id: "only-s1", label: "Only S1" },
  { id: "empty", label: "Empty" },
] as const;
</script>

<template>
  <DataViewPage
    title="Signals"
    notes-title="Contract · signals (capabilities)"
    :scenarios="SCENARIOS"
  >
    <template #notes>
      <ul>
        <li>
          <code>GET /api/environments/:environmentId/capabilities</code>
          extended (proposal 1, no new route). Types:
          <code>shared/capabilities.ts</code>; the sample data is built with
          <code>buildCapabilities</code>.
        </li>
        <li>
          New per signal: <code>collected</code> (false in S8, S11),
          <code>state</code> (<code>active</code> | <code>stopped</code> |
          <code>never_seen</code> | <code>not_collected</code>),
          <code>stoppedDaysAgo</code> (S2 to S7, last seen over 7 days before
          S1), <code>emitsOnChange</code> (S9, S10, no "stopped"),
          <code>unlocks[]</code> (derived from the catalogs),
          <code>docsPath</code>.
        </li>
        <li>
          Coverage shown as "41/48", never a percentage. A signal nothing needs
          reads "Nothing yet".
        </li>
        <li>
          Detail (first seen, unlock, guide, stopped message) sits behind the
          (i) popover.
        </li>
      </ul>
    </template>
    <Scenario
      id="typical"
      title="Typical"
      note="S3 stopped; S8, S11 not collected."
    >
      <SignalCoverage :caps="TYPICAL" />
    </Scenario>
    <Scenario id="only-s1" title="Only agent spans" note="Others never seen.">
      <SignalCoverage :caps="ONLY_S1" />
    </Scenario>
    <Scenario id="empty" title="Empty" note="No span yet.">
      <SignalCoverage :caps="NOTHING_YET" />
    </Scenario>
  </DataViewPage>
</template>
