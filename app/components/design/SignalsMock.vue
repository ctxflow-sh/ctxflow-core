<script setup lang="ts">
/** Mockup of the Signals page: S1 to S11 with their state, coverage and what each one unlocks. */
import {
  BookOpen,
  CircleCheck,
  CircleSlash,
  Hourglass,
  TriangleAlert,
} from "@lucide/vue";
import DocLinkedText from "@/components/views/DocLinkedText.vue";
import { Badge } from "@/components/ui/badge";
import { formatDateTime } from "@/lib/format";
import type { SignalState, SignalsView } from "@/design/signals";

defineProps<{ data: SignalsView }>();

const STATE_LABEL: Record<SignalState, string> = {
  active: "Active",
  stopped: "Stopped",
  never_seen: "Never seen",
  not_collected: "Not collected by this version",
};
const CARD: Record<SignalState, string> = {
  active: "border-border bg-card",
  stopped: "border-warning/60 bg-warning/5",
  never_seen: "border-dashed border-border bg-muted/20",
  not_collected: "border-dashed border-border bg-muted/20",
};
const TONE: Record<SignalState, string> = {
  active: "text-success",
  stopped: "text-warning",
  never_seen: "text-muted-foreground",
  not_collected: "text-muted-foreground",
};
const KIND_LABEL = { metric: "metric", omission: "omission", view: "view" };
</script>

<template>
  <div class="flex flex-col gap-3" data-testid="signals-view">
    <p
      v-if="data.turnsLastSeen === null"
      class="rounded-lg border border-dashed border-border bg-muted/20 p-4 text-sm text-muted-foreground"
      data-testid="signals-empty"
    >
      No span received yet in this environment. Every signal shows "never seen"
      until the first agent turn arrives.
    </p>
    <ul class="flex flex-col gap-2">
      <li
        v-for="s in data.signals"
        :key="s.signal"
        :class="['rounded-lg border p-4', CARD[s.state]]"
        :data-testid="`signal-${s.signal}`"
        :data-state="s.state"
      >
        <div class="flex flex-wrap items-start gap-x-4 gap-y-2">
          <div class="min-w-48 flex-1">
            <p class="flex items-center gap-2">
              <span
                class="rounded bg-muted px-1.5 py-0.5 font-mono text-[11px]"
                >{{ s.signal }}</span
              >
              <span class="font-medium">{{ s.name }}</span>
            </p>
            <p
              class="mt-1.5 flex items-center gap-1.5 text-xs"
              :class="TONE[s.state]"
              data-testid="signal-state"
            >
              <CircleCheck v-if="s.state === 'active'" class="size-3.5" />
              <TriangleAlert
                v-else-if="s.state === 'stopped'"
                class="size-3.5"
              />
              <CircleSlash
                v-else-if="s.state === 'not_collected'"
                class="size-3.5"
              />
              <Hourglass v-else class="size-3.5" />
              {{ STATE_LABEL[s.state] }}
            </p>
          </div>

          <dl
            v-if="s.collected"
            class="grid grid-cols-[repeat(3,minmax(7rem,auto))] gap-x-6 gap-y-0.5 text-xs"
          >
            <div>
              <dt class="text-muted-foreground">First seen</dt>
              <dd class="tabular-nums" data-testid="signal-first-seen">
                {{ s.firstSeen ? formatDateTime(s.firstSeen) : "never" }}
              </dd>
            </div>
            <div>
              <dt class="text-muted-foreground">
                {{ s.emitsOnChange ? "Last event" : "Last seen" }}
              </dt>
              <dd class="tabular-nums" data-testid="signal-last-seen">
                {{ s.lastSeen ? formatDateTime(s.lastSeen) : "never" }}
              </dd>
            </div>
            <div>
              <dt class="text-muted-foreground">Coverage</dt>
              <dd class="tabular-nums" data-testid="signal-coverage">
                <template v-if="s.coverage"
                  >{{ s.coverage.numerator }} of
                  {{ s.coverage.denominator }} turns</template
                >
                <span v-else class="text-muted-foreground">n/a</span>
              </dd>
            </div>
          </dl>
        </div>

        <p
          v-if="s.state === 'stopped'"
          class="mt-3 flex items-start gap-2 text-[13px] text-warning"
          data-testid="signal-stopped"
        >
          <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
          <span
            ><strong>{{ s.signal }} {{ s.name }}</strong> stopped arriving
            {{ s.stoppedDaysAgo }} days ago while turns keep arriving. Last seen
            {{ s.lastSeen ? formatDateTime(s.lastSeen) : "" }} UTC. What needs
            it is hidden meanwhile. Check the instrumentation of the
            agent.</span
          >
        </p>

        <p
          v-if="s.emitsOnChange && s.state === 'active'"
          class="mt-3 text-xs text-muted-foreground"
          data-testid="signal-on-change-note"
        >
          Observers send events only on changes: a quiet period does not mean
          the observer stopped, so this signal has no "stopped" state.
        </p>

        <p
          v-if="s.unlockedBy"
          class="mt-3 flex flex-wrap items-baseline gap-x-1.5 text-[13px]"
          data-testid="signal-unlocked-by"
        >
          <template v-if="s.collected">
            <span class="text-muted-foreground">Unlocked by</span>
            <span><DocLinkedText :text="s.unlockedBy" :code="s.signal" /></span>
            <NuxtLink
              v-if="s.docsPath"
              :to="s.docsPath"
              class="inline-flex items-center gap-1 text-primary underline underline-offset-2"
              data-testid="doc-link"
              ><BookOpen class="size-3.5" aria-hidden="true" />guide</NuxtLink
            >
          </template>
          <span v-else class="text-muted-foreground">{{ s.unlockedBy }}</span>
        </p>

        <div class="mt-3" data-testid="signal-unlocks">
          <p class="mb-1 text-xs text-muted-foreground">
            {{ s.state === "active" ? "Enables" : "Would enable" }}
          </p>
          <ul v-if="s.unlocks.length > 0" class="flex flex-wrap gap-1.5">
            <li v-for="u in s.unlocks" :key="`${u.kind}-${u.id}`">
              <Badge
                variant="outline"
                class="gap-1.5 font-normal"
                data-testid="unlock-chip"
                :data-kind="u.kind"
                ><span class="font-mono text-[10px] text-muted-foreground">{{
                  KIND_LABEL[u.kind]
                }}</span
                >{{ u.label }}</Badge
              >
            </li>
          </ul>
          <p v-else class="text-xs text-muted-foreground">
            Nothing yet: no metric, omission or view needs this signal in this
            version.
          </p>
        </div>
      </li>
    </ul>
  </div>
</template>
