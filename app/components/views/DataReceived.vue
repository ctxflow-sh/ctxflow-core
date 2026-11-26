<script setup lang="ts">
/**
 * What the environment sends, grouped as agent and ingestion: one status word per row (receiving,
 * stopped N d, never received) and the signal code, coverage and what it unlocks behind the (i).
 * The signals this version does not collect are one line under the groups. The state, the stopped
 * days and the unlocks come from the API; the UI only shows them.
 */
import { TriangleAlert } from "@lucide/vue";
import {
  ATTRIBUTE_LIMITS,
  IGNORED_ATTRIBUTES_DAYS,
  custodyKeyState,
  type CustodyMode,
  type IgnoredAttributeReason,
  type EnvironmentCapabilities,
  type SignalCapability,
  type SignalId,
} from "#shared/capabilities";
import type { SignalUnlock } from "#shared/data-views";
import {
  SILENT_AFTER_MS,
  sideTone,
  type EnvironmentKind,
} from "#shared/environment-status";
import InfoPopover from "@/components/views/InfoPopover.vue";
import { Badge } from "@/components/ui/badge";
import { CUSTODY_GUIDE_PATH } from "#shared/docs";
import { formatDateTime, formatDay } from "@/lib/format";
import { TONE_TEXT, type StateTone } from "@/lib/state-tone";

const props = defineProps<{
  caps: EnvironmentCapabilities;
  /** Clock in ms; null until the page has mounted (rows then follow the capability state). */
  now?: number | null;
  kind?: EnvironmentKind;
}>();

const AGENT: readonly SignalId[] = ["S1", "S2", "S3", "S4", "S5", "S6", "S7"];
const INGESTION: readonly SignalId[] = ["S9", "S10"];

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
  s: SignalCapability,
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
    text: `silent ${Math.floor(age / DAY_MS)} d`,
    tone: sideTone("silent", props.kind ?? "other", side),
  };
}
const DOT: Record<StateTone, string> = {
  ok: "bg-success",
  attention: "border-2 border-warning",
  failed: "bg-destructive",
  neutral: "border-2 border-muted-foreground/60",
};
/** What the declared custody mode means for the text, in one line. */
const CUSTODY_LINE: Record<CustodyMode | "undeclared", string> = {
  off: "Custody off: the SDK sends text.",
  on: "Custody on: the SDK removes text before sending.",
  collector: "Custody in the collector: text is removed in your network.",
  undeclared: "Custody mode not declared by the SDK.",
};
/** Whether the SDK declared a custody key, and whether the agent and the ingestion agree on it. */
const key = computed(() => custodyKeyState(props.caps.custodyKeys));
/** When the newest key id was last declared (ISO 8601); null without one. */
const lastDeclared = computed(
  () => props.caps.custodyKeys[0]?.lastSeen ?? null,
);
/** Attributes the ingest left out in the period (ADR-015): one line, the why behind the (i). */
const ignored = computed(() => props.caps.ignoredAttributes);
const LIMITS_LINE = `more than ${ATTRIBUTE_LIMITS.perList} attributes in a span, event or link, a key over ${ATTRIBUTE_LIMITS.keyChars} characters, a value over ${ATTRIBUTE_LIMITS.valueChars / 1024} KiB or a list over ${ATTRIBUTE_LIMITS.listItems.toLocaleString("en-US")} items.`;
const IGNORED_REASON: Record<IgnoredAttributeReason, string> = {
  unknown_key: "unknown key",
  over_limit: "over a limit",
};
const KIND_LABEL: Record<SignalUnlock["kind"], string> = {
  metric: "metric",
  omission: "omission",
  view: "view",
};
</script>

<template>
  <div class="flex flex-col gap-4 sm:gap-5" data-testid="signals-view">
    <section
      v-for="g in groups"
      :key="g.id"
      class="rounded-lg border border-border bg-card"
      :data-testid="`received-${g.id}`"
    >
      <h2 class="px-4 pt-3 pb-1 text-xs text-muted-foreground sm:px-5">
        {{ g.label }}
      </h2>
      <ul>
        <li
          v-for="s in g.rows"
          :key="s.signal"
          class="grid grid-cols-[0.75rem_minmax(0,1fr)_auto_1.25rem] items-center gap-3 px-4 py-2.5 text-sm sm:grid-cols-[0.75rem_minmax(0,1fr)_8rem_7rem_1.25rem] sm:px-5"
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
            class="hidden text-muted-foreground tabular-nums sm:inline"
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
            <p
              class="font-mono text-xs text-muted-foreground"
              data-testid="received-code"
            >
              {{ s.signal }}
            </p>
            <p v-if="s.coverage" data-testid="received-coverage">
              {{ s.coverage.numerator }} of {{ s.coverage.denominator }} carry
              it.
            </p>
            <p v-if="s.state === 'stopped'" data-testid="signal-stopped">
              Stopped {{ s.stoppedDaysAgo }} days ago while turns keep arriving.
              Figures that need it cover until
              {{ s.lastSeen ? formatDay(s.lastSeen) : "" }}. Check the
              instrumentation of the agent.
            </p>
            <p
              v-if="s.firstSeen"
              class="text-muted-foreground"
              data-testid="signal-first-seen"
            >
              First seen {{ formatDateTime(s.firstSeen) }} UTC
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
      </ul>
    </section>

    <p
      class="flex items-center gap-1.5 px-1 text-sm text-muted-foreground"
      data-testid="custody-mode"
      :data-mode="caps.custodyMode ?? 'undeclared'"
    >
      {{ CUSTODY_LINE[caps.custodyMode ?? "undeclared"] }}
      <InfoPopover label="custody mode" testid="custody-mode-info">
        <p>
          Declared by the SDK (<code class="font-mono text-xs"
            >ctxflow.custody.mode</code
          >). Text that reaches ctxflow is kept only when the project's Store
          text setting is on, for the days the project sets.
        </p>
      </InfoPopover>
    </p>
    <p
      v-if="key.state === 'configured'"
      class="flex items-center gap-1.5 px-1 text-sm text-muted-foreground"
      data-testid="custody-key"
      data-state="configured"
    >
      Key configured
      <span class="font-mono text-xs" data-testid="custody-key-id">{{
        key.keyId
      }}</span>
      <InfoPopover label="custody key" testid="custody-key-info">
        <p>
          Id of the CTXFLOW_HMAC_KEY the SDK runs with (<code
            class="font-mono text-xs"
            >ctxflow.custody.key_id</code
          >). It names the key without revealing it.
        </p>
        <p v-if="lastDeclared" class="text-muted-foreground">
          Last declared {{ formatDateTime(lastDeclared) }} UTC.
        </p>
      </InfoPopover>
    </p>
    <p
      v-else-if="key.state === 'mismatch'"
      class="flex flex-wrap items-center gap-x-2 gap-y-1 rounded-md border border-warning/60 bg-warning/5 px-3 py-1.5 text-[13px] text-warning"
      data-testid="custody-key"
      data-state="mismatch"
    >
      <TriangleAlert class="size-3.5 shrink-0" aria-hidden="true" />
      <span
        >Different keys:
        <span class="font-mono" data-testid="custody-key-ids">{{
          key.keyIds.join(" · ")
        }}</span></span
      >
      <InfoPopover
        label="different keys"
        text="Producers of this environment declared more than one CTXFLOW_HMAC_KEY in the last 7 days. Chunk ids and hashes made with different keys do not join: lineage and stale context cannot be measured across them. Set the same key in the agent, the ingestion and the collector."
        :docs-path="CUSTODY_GUIDE_PATH"
        testid="custody-key-info"
      />
    </p>
    <p
      v-if="ignored.total > 0"
      class="flex items-center gap-1.5 px-1 text-sm text-muted-foreground"
      data-testid="ignored-attributes"
      :data-total="ignored.total"
    >
      {{ ignored.total.toLocaleString("en-US") }}
      {{ ignored.total === 1 ? "attribute" : "attributes" }} ignored in the last
      {{ IGNORED_ATTRIBUTES_DAYS }} days
      <InfoPopover label="ignored attributes" testid="ignored-attributes-info">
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
          Last counted {{ formatDateTime(ignored.lastSeen) }} UTC. They are not
          stored.
        </p>
      </InfoPopover>
    </p>
    <p
      v-if="notCollected.length > 0"
      class="flex items-center gap-1.5 px-1 text-sm text-muted-foreground"
      data-testid="not-collected"
    >
      Not collected yet: {{ notCollected.map((s) => s.name).join(", ") }}
      <InfoPopover label="not collected" testid="not-collected-info">
        <p
          v-for="s in notCollected"
          :key="s.signal"
          data-testid="signal-not-collected"
          :data-signal="s.signal"
        >
          <span class="font-medium">{{ s.name }}</span>
          <span class="font-mono text-xs text-muted-foreground">
            {{ s.signal }}</span>: {{ s.unlockedBy }}
        </p>
      </InfoPopover>
    </p>
  </div>
</template>
