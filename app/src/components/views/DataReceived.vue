<script setup lang="ts">
/**
 * What the environment sends, grouped as agent and ingestion: one status word per row (receiving,
 * stopped N d, never received) and the signal code, coverage and what it unlocks behind the (i).
 * Each group ends with its derived rows (calls, record reads, record writes): no S-signal, the core
 * reads them from the rows it keeps. The signals this version does not collect are one line under
 * the groups. The state, the stopped
 * days and the unlocks come from the API; the UI only shows them.
 */
import { computed } from "vue";
import {
  ATTRIBUTE_LIMITS,
  IGNORED_ATTRIBUTES_DAYS,
  type SignalId,
} from "#shared/capabilities";
import {
  SILENT_AFTER_MS,
  sideTone,
  type EnvironmentKind,
} from "#shared/environment-status";
import InfoPopover from "@/components/views/InfoPopover.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import { Badge } from "@/components/ui/badge";
import { formatDateTime, formatDay, plural } from "@/lib/format";
import { TONE_TEXT, type StateTone } from "@/lib/state-tone";
import type {
  AnalyticsDerivedCapability as DerivedCapability,
  AnalyticsSignalUnlock as SignalUnlock,
  AnalyticsEnvironmentCapabilitiesBody as EnvironmentCapabilities,
  AnalyticsSignalCapabilityBody as SignalCapability,
  AnalyticsIgnoredAttributeKey,
} from "@/generated/api/types.gen";

const props = defineProps<{
  caps: EnvironmentCapabilities;
  /** Clock in ms; null until the page has mounted (rows then follow the capability state). */
  now?: number | null;
  kind?: EnvironmentKind;
}>();

const AGENT: readonly SignalId[] = [
  "agent-turns",
  "identity",
  "tools",
  "retrieval-ids",
  "item-metadata",
  "item-hash",
];
const INGESTION: readonly SignalId[] = ["index-writes", "source-reads"];

const groups = computed(() =>
  [
    {
      id: "agent",
      side: "agent" as const,
      label: "From the agent",
      signals: AGENT,
    },
    {
      id: "ingestion",
      side: "ingestion" as const,
      label: "From the ingestion",
      signals: INGESTION,
    },
  ].map((g) => ({
    ...g,
    rows: props.caps.signals.filter((s) => g.signals.includes(s.signal)),
    derived: props.caps.derived.filter((d) => d.side === g.side),
  })),
);
const notCollected = computed(() =>
  props.caps.signals.filter((s) => s.state === "not_collected"),
);

const DAY_MS = 86_400_000;
/**
 * The one state word of a row and its tone. The age rule is the one of the status line: a signal
 * whose last event is over `SILENT_AFTER_MS` old is silent (amber for the agent outside
 * Development, grey otherwise; the ingestion is never an alert). A signal that stopped while turns
 * keep arriving keeps its own word.
 */
function stateOf(
  s: Pick<SignalCapability, "state" | "stoppedDaysAgo" | "lastSeen">,
  side: "agent" | "ingestion",
): { text: string; tone: StateTone } {
  if (s.state === "not_collected")
    return { text: "not collected", tone: "neutral" };
  if (s.state === "never_seen")
    return { text: "never received", tone: "neutral" };
  if (s.state === "stopped")
    return { text: `stopped ${s.stoppedDaysAgo ?? "?"} d`, tone: "attention" };
  const age =
    s.lastSeen === null || props.now == null
      ? 0
      : props.now - Date.parse(s.lastSeen);
  if (age <= SILENT_AFTER_MS || s.lastSeen === null)
    return { text: "receiving", tone: "ok" };
  return {
    text: `no data ${Math.floor(age / DAY_MS)} d`,
    tone: sideTone("silent", props.kind ?? "other", side),
  };
}
/** A derived row is `active` once its rows exist, else `never_seen`; it is never stopped. */
function derivedAs(
  d: DerivedCapability,
): Pick<SignalCapability, "state" | "stoppedDaysAgo" | "lastSeen"> {
  return {
    state: d.present ? "active" : "never_seen",
    stoppedDaysAgo: null,
    lastSeen: d.lastSeen,
  };
}
/** "8/9": the rows of a group that are receiving, over all its rows (signals and derived). */
function receivingOf(g: {
  side: "agent" | "ingestion";
  rows: SignalCapability[];
  derived: DerivedCapability[];
}): string {
  const states = [
    ...g.rows.map((r) => stateOf(r, g.side)),
    ...g.derived.map((d) => stateOf(derivedAs(d), g.side)),
  ];
  return `${states.filter((t) => t.tone === "ok").length}/${states.length}`;
}
const DOT: Record<StateTone, string> = {
  ok: "bg-success",
  attention: "border-2 border-warning",
  failed: "bg-destructive",
  neutral: "border-2 border-muted-foreground/60",
};
/** What the ingest left out in the period: one line, the why behind the (i). */
const ignored = computed(() => props.caps.ignoredAttributes);
const LIMITS_LINE = `more than ${ATTRIBUTE_LIMITS.perList} attributes in a span, event or link, a key over ${ATTRIBUTE_LIMITS.keyChars} characters, a value over ${ATTRIBUTE_LIMITS.valueChars / 1024} KiB or a list over ${ATTRIBUTE_LIMITS.listItems.toLocaleString("en-US")} items, or a URL attribute (url.full and the like) whose value is not a string.`;
const IGNORED_REASON: Record<AnalyticsIgnoredAttributeKey["reason"], string> = {
  unknown_key: "unknown key",
  over_limit: "over a limit",
  unusable_evaluation: "no score",
};
const KIND_LABEL: Record<SignalUnlock["kind"], string> = {
  metric: "metric",
  omission: "omission",
  view: "view",
};
</script>

<template>
  <div
    class="flex flex-col lg:min-h-0 lg:flex-1 lg:overflow-auto"
    data-testid="signals-view"
  >
    <div class="grid items-start border-b border-border lg:grid-cols-2">
      <Panel
        v-for="g in groups"
        :key="g.id"
        class="border-b border-border last:border-b-0 lg:border-b-0 lg:border-r lg:last:border-r-0"
        :data-testid="`received-${g.id}`"
      >
        <template #header>
          <PanelHeader :title="g.label" :count="receivingOf(g)" />
        </template>
        <ul>
          <li
            v-for="s in g.rows"
            :key="s.signal"
            class="grid grid-cols-[0.75rem_minmax(0,1fr)_auto_1.25rem] items-center gap-3 border-b border-border/60 px-3.5 py-1.5 text-[13px] sm:grid-cols-[0.75rem_minmax(0,1fr)_7rem_4.5rem_1.25rem] lg:grid-cols-[0.75rem_minmax(0,1fr)_auto_1.25rem] xl:grid-cols-[0.75rem_minmax(0,1fr)_7rem_4.5rem_1.25rem]"
            :data-testid="`received-row-${s.signal}`"
            :data-state="s.state"
          >
            <span
              :class="['size-2 rounded-full', DOT[stateOf(s, g.side).tone]]"
              aria-hidden="true"
            />
            <span class="truncate">{{ s.name }}</span>
            <span
              :class="['tabular-nums', TONE_TEXT[stateOf(s, g.side).tone]]"
              data-testid="received-state"
              >{{ stateOf(s, g.side).text }}</span
            >
            <span
              class="hidden text-muted-foreground tabular-nums sm:inline lg:hidden xl:inline"
              :title="s.emitsOnChange ? 'Last event' : 'Last seen'"
              data-testid="received-last-seen"
              >{{ s.lastSeen === null ? "—" : formatDay(s.lastSeen) }}</span
            >
            <InfoPopover
              :label="s.name"
              :unlocked-by="s.state === 'active' ? null : s.unlockedBy"
              :docs-path="s.docsPath"
              :code="s.signal"
              :testid="`received-info-${s.signal}`"
            >
              <p v-if="s.coverage" data-testid="received-coverage">
                {{ s.coverage.numerator }} of {{ s.coverage.denominator }} carry
                it.
              </p>
              <p
                v-if="s.state === 'stopped' && s.stoppedDaysAgo !== null"
                data-testid="signal-stopped"
              >
                Stopped {{ plural(s.stoppedDaysAgo, "day") }} ago while turns
                keep arriving. Figures that need it cover until
                {{ s.lastSeen ? formatDay(s.lastSeen) : "" }}. Check the
                instrumentation of the agent.
              </p>
              <p
                v-if="s.firstSeen"
                class="text-muted-foreground"
                data-testid="signal-first-seen"
              >
                First seen {{ formatDateTime(s.firstSeen) }}
              </p>
              <p
                v-if="s.emitsOnChange && s.state === 'active'"
                class="text-muted-foreground"
                data-testid="signal-on-change-note"
              >
                Sent on changes only: a quiet period is not a stop.
              </p>
              <div v-if="s.unlocks.length > 0">
                <p class="mb-1 text-xs text-muted-foreground">
                  {{ s.state === "active" ? "Enables" : "Would enable" }}
                </p>
                <ul class="flex flex-wrap gap-1.5">
                  <li v-for="u in s.unlocks" :key="`${u.kind}-${u.id}`">
                    <Badge
                      variant="outline"
                      class="gap-1.5 font-normal"
                      data-testid="unlock-chip"
                      :data-kind="u.kind"
                      ><span
                        class="font-mono text-[10px] text-muted-foreground"
                        >{{ KIND_LABEL[u.kind] }}</span
                      >{{ u.label }}</Badge
                    >
                  </li>
                </ul>
              </div>
            </InfoPopover>
          </li>
          <li
            v-for="d in g.derived"
            :key="d.id"
            class="grid grid-cols-[0.75rem_minmax(0,1fr)_auto_1.25rem] items-center gap-3 border-b border-border/60 px-3.5 py-1.5 text-[13px] sm:grid-cols-[0.75rem_minmax(0,1fr)_7rem_4.5rem_1.25rem] lg:grid-cols-[0.75rem_minmax(0,1fr)_auto_1.25rem] xl:grid-cols-[0.75rem_minmax(0,1fr)_7rem_4.5rem_1.25rem]"
            :data-testid="`received-row-${d.id}`"
            :data-state="derivedAs(d).state"
          >
            <span
              :class="[
                'size-2 rounded-full',
                DOT[stateOf(derivedAs(d), g.side).tone],
              ]"
              aria-hidden="true"
            />
            <span class="truncate">{{ d.name }}</span>
            <span
              :class="[
                'tabular-nums',
                TONE_TEXT[stateOf(derivedAs(d), g.side).tone],
              ]"
              data-testid="received-state"
              >{{ stateOf(derivedAs(d), g.side).text }}</span
            >
            <span
              class="hidden text-muted-foreground tabular-nums sm:inline lg:hidden xl:inline"
              title="Last seen"
              data-testid="received-last-seen"
              >{{ d.lastSeen === null ? "—" : formatDay(d.lastSeen) }}</span
            >
            <InfoPopover
              :label="d.name"
              :unlocked-by="d.unlockedBy"
              :testid="`received-info-${d.id}`"
            >
              <p
                class="font-mono text-xs text-muted-foreground"
                data-testid="received-code"
              >
                derived
              </p>
            </InfoPopover>
          </li>
        </ul>
      </Panel>
    </div>

    <p
      v-if="ignored.total > 0"
      class="flex items-center gap-1.5 border-b border-border px-4 py-1.5 text-[13px] text-muted-foreground"
      data-testid="ignored-attributes"
      :data-total="ignored.total"
    >
      {{ ignored.total.toLocaleString("en-US") }}
      {{ ignored.total === 1 ? "item" : "items" }} ignored in the last
      {{ IGNORED_ATTRIBUTES_DAYS }} days
      <InfoPopover label="ignored data" testid="ignored-attributes-info">
        <p
          v-if="ignored.byReason.unknown_key > 0"
          data-testid="ignored-reason"
          data-reason="unknown_key"
        >
          {{ ignored.byReason.unknown_key.toLocaleString("en-US") }} with an
          unknown <code class="font-mono text-xs">ctxflow.*</code> key: your SDK
          is newer than this core. Update the core to keep them.
        </p>
        <p
          v-if="ignored.byReason.over_limit > 0"
          data-testid="ignored-reason"
          data-reason="over_limit"
        >
          {{ ignored.byReason.over_limit.toLocaleString("en-US") }} over a
          limit: {{ LIMITS_LINE }}
        </p>
        <p
          v-if="ignored.byReason.unusable_evaluation > 0"
          data-testid="ignored-reason"
          data-reason="unusable_evaluation"
        >
          {{ ignored.byReason.unusable_evaluation.toLocaleString("en-US") }}
          evaluation results with no score: a score needs a name and a number
          from 0 to 1 that fits its field, within the limit of one request.
          Their events stay in the span.
        </p>
        <ul class="flex flex-col gap-0.5" data-testid="ignored-keys">
          <li
            v-for="k in ignored.topKeys"
            :key="`${k.reason}:${k.key}`"
            class="flex items-baseline justify-between gap-3"
            data-testid="ignored-key"
            :data-reason="k.reason"
          >
            <span class="min-w-0 truncate font-mono text-xs" :title="k.key">{{
              k.key
            }}</span>
            <span class="shrink-0 text-xs text-muted-foreground tabular-nums"
              >{{ k.count.toLocaleString("en-US") }} ·
              {{ IGNORED_REASON[k.reason] }}</span
            >
          </li>
        </ul>
        <p v-if="ignored.lastSeen" class="text-muted-foreground">
          Last counted {{ formatDateTime(ignored.lastSeen) }}. They are not
          stored.
        </p>
      </InfoPopover>
    </p>
    <p
      v-if="notCollected.length > 0"
      class="flex items-center gap-1.5 border-b border-border px-4 py-1.5 text-[13px] text-muted-foreground"
      data-testid="not-collected"
    >
      Not collected by this version:
      {{ notCollected.map((s) => s.name).join(", ") }}
      <InfoPopover label="not collected" testid="not-collected-info">
        <p
          v-for="s in notCollected"
          :key="s.signal"
          data-testid="signal-not-collected"
          :data-signal="s.signal"
        >
          <span class="font-medium">{{ s.name }}</span>:
          {{ s.unlockedBy }}
        </p>
      </InfoPopover>
    </p>
  </div>
</template>
