<script setup lang="ts">
/**
 * One step of a run: its status, attempt, times and what it took and made (counts per kind). A step a
 * later attempt took over is muted and says "retried". The detail has the declared keys, the turns of the
 * agents inside it and its calls. Never content: names, counts and states.
 */
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { ref, computed, useId } from "vue";
import { RouterLink } from "vue-router";
import {
  ChevronRight,
  CircleCheck,
  CircleX,
  Hourglass,
  Undo2,
} from "@lucide/vue";
import type { Component } from "vue";
import { displayName, turnLabel } from "#shared/display-name";
import OperationLine from "@/components/views/OperationLine.vue";
import { formatClock, formatSpan } from "@/lib/format";
import { countsText } from "@/lib/pipeline-steps";
import LedgerSeqLink from "@/components/ledger/LedgerSeqLink.vue";
import { spanTo } from "@/lib/trace-links";
import type { AnalyticsStepView as StepView } from "@/generated/api/types.gen";

const props = defineProps<{
  step: StepView;
  turnTo: (turnRef: string) => string;
}>();

const pathOf = useEnvPathOf();
const open = ref(false);
const uid = useId();
const detailId = computed(
  () => `step-detail-${uid}-${props.step.traceId}:${props.step.spanId}`,
);

const label = (s: StepView): string =>
  displayName({ kind: "step", name: s.name }).label;
type Look = { icon: Component; tone: string; word: string; key: string };
function lookOf(s: StepView): Look {
  if (s.status === "failed") {
    return s.superseded
      ? {
          icon: Undo2,
          tone: "text-muted-foreground",
          word: "retried",
          key: "retried",
        }
      : {
          icon: CircleX,
          tone: "text-destructive",
          word: "failed",
          key: "failed",
        };
  }
  return s.endedAt === null
    ? {
        icon: Hourglass,
        tone: "text-muted-foreground",
        word: "open",
        key: "open",
      }
    : { icon: CircleCheck, tone: "text-success", word: "ok", key: "ok" };
}
const duration = (s: StepView): string | null =>
  formatSpan(s.startedAt, s.endedAt);
/** `1 document → 50 chunks`; a side with nothing is left out. */
function flow(s: StepView): string {
  const from = countsText(s.inputs);
  const to = countsText(s.outputs);
  if (from === "" && to === "") return "";
  return `${from === "" ? "—" : from} → ${to === "" ? "—" : to}`;
}
const declared = (s: StepView): [string, string][] =>
  Object.entries(s.declared);
</script>

<template>
  <li
    data-testid="step-row"
    :data-status="step.status"
    :data-superseded="String(step.superseded)"
    :data-nested="String(step.parentSpanRef !== null)"
  >
    <button
      type="button"
      class="grid w-full grid-cols-[minmax(0,1fr)_1rem] items-center gap-x-3 gap-y-1 px-3 py-2.5 text-left outline-none hover:bg-accent/30 focus-visible:bg-accent/40 sm:grid-cols-[minmax(0,1fr)_5rem_4rem_minmax(0,16rem)_1rem] sm:px-4"
      :aria-expanded="open"
      :aria-controls="detailId"
      data-testid="step-toggle"
      @click="open = !open"
    >
      <span class="flex min-w-0 items-center gap-2">
        <component
          :is="lookOf(step).icon"
          :class="['size-4 shrink-0', lookOf(step).tone]"
          aria-hidden="true"
        />
        <span class="sr-only">{{ lookOf(step).word }}</span>
        <span
          :class="[
            'min-w-0 truncate',
            step.superseded ? 'text-muted-foreground' : 'font-medium',
          ]"
          data-testid="step-name"
          >{{ label(step) }}</span
        >
        <span
          v-if="step.attempt !== null"
          class="shrink-0 text-sm text-muted-foreground"
          >try {{ step.attempt }}</span
        >
        <span
          v-if="step.superseded"
          class="shrink-0 text-sm text-muted-foreground"
          >retried</span
        >
        <span
          v-else-if="step.status === 'failed'"
          class="shrink-0 text-sm text-destructive"
          >failed</span
        >
        <span
          v-if="step.parentSpanRef !== null"
          class="shrink-0 text-xs text-muted-foreground"
          >nested</span
        >
      </span>
      <span
        class="col-start-1 row-start-2 pl-6 text-sm text-muted-foreground tabular-nums sm:col-start-auto sm:row-start-auto sm:pl-0"
        >{{ formatClock(step.startedAt)
        }}<span class="sm:hidden"
          ><template v-if="duration(step)">
            · {{ duration(step) }}</template
          ></span
        ></span
      >
      <span
        class="hidden text-sm text-muted-foreground tabular-nums sm:block"
        >{{ duration(step) ?? (step.endedAt === null ? "open" : "—") }}</span
      >
      <span
        class="col-start-1 row-start-3 min-w-0 truncate pl-6 text-sm tabular-nums sm:col-start-auto sm:row-start-auto sm:pl-0"
        data-testid="step-flow"
        >{{ flow(step)
        }}<span v-if="step.discarded > 0" class="text-muted-foreground">
          · {{ step.discarded }} discarded</span
        ></span
      >
      <ChevronRight
        :class="[
          'col-start-2 row-start-1 size-4 text-muted-foreground transition-transform sm:col-start-auto sm:row-start-auto',
          open ? 'rotate-90' : '',
        ]"
        aria-hidden="true"
      />
    </button>
    <div
      v-if="open"
      :id="detailId"
      class="flex flex-col gap-2 border-t border-dashed border-border bg-muted/30 px-3 py-3 text-sm sm:px-4 sm:pl-10"
      data-testid="step-detail"
    >
      <dl class="flex flex-wrap gap-x-5 gap-y-1">
        <div class="flex gap-1.5">
          <dt class="text-muted-foreground">Inputs</dt>
          <dd data-testid="step-inputs">
            {{ countsText(step.inputs) || "none" }}
          </dd>
        </div>
        <div class="flex gap-1.5">
          <dt class="text-muted-foreground">Outputs</dt>
          <dd data-testid="step-outputs">
            {{ countsText(step.outputs) || "none" }}
          </dd>
        </div>
        <div v-if="step.serviceName" class="flex gap-1.5">
          <dt class="text-muted-foreground">Writer</dt>
          <dd>
            <RouterLink
              :to="{
                path: pathOf('pipelines'),
                query: { worker: step.serviceName },
              }"
              class="text-primary underline-offset-2 hover:underline"
              data-testid="step-worker-link"
              >{{ step.serviceName }}</RouterLink
            >
          </dd>
        </div>
      </dl>
      <p>
        <RouterLink
          :to="spanTo(pathOf, step.span)"
          class="text-primary underline-offset-2 hover:underline"
          data-testid="step-span-link"
          >View span</RouterLink
        >
        <LedgerSeqLink
          :seq="step.span.ledgerSeq"
          testid="step-ledger-link"
          class="ml-3"
        />
      </p>
      <dl
        v-if="declared(step).length > 0"
        class="flex flex-wrap gap-x-4 gap-y-0.5 font-mono text-xs"
        data-testid="step-declared"
      >
        <div v-for="[k, v] in declared(step)" :key="k" class="flex gap-1">
          <dt class="text-muted-foreground">{{ k }}</dt>
          <dd>{{ v }}</dd>
        </div>
      </dl>
      <div v-if="step.notThroughCount > 0" data-testid="step-not-through">
        <p class="text-muted-foreground">Not through</p>
        <ul class="font-mono text-xs">
          <li
            v-for="n in step.notThrough"
            :key="`${n.kind}:${n.ref}:${n.versionLabel ?? ''}`"
            class="break-all"
            data-testid="step-not-through-input"
          >
            <RouterLink
              v-if="n.kind !== ''"
              :to="{
                path: pathOf('pipelines'),
                query: { artifactKind: n.kind, artifactRef: n.ref },
              }"
              class="text-primary underline-offset-2 hover:underline"
              data-testid="step-not-through-link"
              >{{ n.kind }} {{ n.ref }}</RouterLink
            ><template v-else>value {{ n.ref }}</template
            ><template v-if="n.versionLabel"> · {{ n.versionLabel }}</template>
          </li>
        </ul>
        <p
          v-if="step.notThroughCount > step.notThrough.length"
          class="text-xs text-muted-foreground"
        >
          +{{ step.notThroughCount - step.notThrough.length }} more not shown.
        </p>
      </div>
      <p v-if="step.turns.length > 0" class="flex flex-wrap gap-x-3 gap-y-1">
        <span class="text-muted-foreground">Turns</span>
        <RouterLink
          v-for="t in step.turns"
          :key="t.ref"
          :to="turnTo(t.ref)"
          class="text-primary underline-offset-2 hover:underline"
          data-testid="step-turn"
          >{{ turnLabel(t.seq)
          }}<template v-if="t.agentName">
            · {{ t.agentName }}</template
          ></RouterLink
        >
      </p>
      <div v-if="step.calls.length > 0">
        <p class="text-muted-foreground">Calls</p>
        <ul class="divide-y divide-border/60" data-testid="step-calls">
          <OperationLine v-for="op in step.calls" :key="op.id" :op="op" />
        </ul>
        <p v-if="step.callsTruncated" class="text-xs text-muted-foreground">
          Only the first calls are shown.
        </p>
      </div>
    </div>
  </li>
</template>
