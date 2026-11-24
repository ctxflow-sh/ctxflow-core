<script setup lang="ts">
/** Mockup (M13 T1): Signals page, what each signal is, whether it arrives and what it unlocks. */
import DataViewPage from "@/components/design/DataViewPage.vue";
import Scenario from "@/components/design/Scenario.vue";
import SignalsMock from "@/components/design/SignalsMock.vue";
import { NOTHING_YET, ONLY_S1, TYPICAL } from "@/design/signals";

useHead({ title: "Signals · design · ctxflow" });

const SCENARIOS = [
  { id: "typical", label: "Typical, one stopped" },
  { id: "only-s1", label: "Only S1" },
  { id: "empty", label: "Nothing received" },
] as const;
</script>

<template>
  <DataViewPage
    title="Signals"
    description="What this environment sends (S1 to S11), when it was first and last seen, and what each signal enables."
    notes-title="Proposed contract for shared/data-views.ts · signals (capabilities)"
    :scenarios="SCENARIOS"
  >
    <template #notes>
      <h3>Endpoint</h3>
      <p>
        <code>GET /api/environments/:environmentId/capabilities</code> extended
        (proposal 1: no new route). The current fields (<code>signal</code>,
        <code>name</code>, <code>present</code>, <code>firstSeen</code>,
        <code>lastSeen</code>, <code>coverage</code>, <code>unlockedBy</code>)
        do not change. Types in <code>app/design/signals.ts</code>.
      </p>
      <h3>New fields per signal</h3>
      <ul>
        <li>
          <code>collected: boolean</code>: false in S8 and S11. Shown as "Not
          collected by this version", never as "n/a" with an
          <code>unlockedBy</code> that would be a false promise.
          <code>unlockedBy</code> then names the milestone.
        </li>
        <li>
          <code>state</code>: <code>active</code> | <code>stopped</code> |
          <code>never_seen</code> | <code>not_collected</code>.
        </li>
        <li>
          <code>stoppedDaysAgo</code>: for S2 to S7 only, when
          <code>lastSeen</code> is more than 7 days before the S1
          <code>lastSeen</code>. The row opens, in warning tone, with the text
          "stopped arriving N days ago while turns keep arriving". S9 and S10
          have no <code>stopped</code>.
        </li>
        <li>
          <code>emitsOnChange: boolean</code> (S9, S10): the row says "Last
          event" and the note "observers send events only on changes".
        </li>
        <li>
          <code
            >unlocks: { kind: "metric" | "omission" | "view"; id; label
            }[]</code
          >: derived by the API from <code>METRIC_CATALOG.requires</code>,
          <code>OMISSION_CATALOG.requires</code> and
          <code>DATA_VIEW_CATALOG.requires</code>. Nothing is written by hand
          per signal. A signal that nothing needs says so, not an empty box.
        </li>
        <li>
          <code>docsPath</code>: guide section of the integration (closes the H4
          backlog row for these views).
        </li>
      </ul>
      <h3>Statuses</h3>
      <ul>
        <li>
          <strong>available</strong> = <code>active</code>;
          <strong>partial</strong> = <code>active</code> with coverage below
          "all" (shown as "41 of 48 turns", never a percentage);
          <strong>unavailable</strong> = <code>never_seen</code> (with
          <code>unlockedBy</code> and guide); <strong>stopped</strong> = new,
          warning.
        </li>
      </ul>
    </template>
    <Scenario
      id="typical"
      title="Typical"
      note="A RAG agent with observers: S3 stopped 9 days ago, S8 and S11 not collected, S9 and S10 on change."
    >
      <SignalsMock :data="TYPICAL" />
    </Scenario>
    <Scenario
      id="only-s1"
      title="Only agent spans"
      note="Every other signal is never seen, with its unlock and guide link."
    >
      <SignalsMock :data="ONLY_S1" />
    </Scenario>
    <Scenario
      id="empty"
      title="Empty"
      note="No span received yet: nothing is active, nothing is shown as stopped."
    >
      <SignalsMock :data="NOTHING_YET" />
    </Scenario>
  </DataViewPage>
</template>
