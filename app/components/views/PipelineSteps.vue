<script setup lang="ts">
/**
 * The steps of a run as a tree (spec 7-3, design 06): one row per step with its status, attempt,
 * times and what it took and made (counts per kind). A step a later attempt took over is muted and
 * says "retried". The detail of a row has the declared keys, the turns of the agents inside it and its
 * calls. Never content: names, counts and states.
 */
import {
  ChevronRight,
  CircleCheck,
  CircleX,
  Hourglass,
  Undo2,
} from "@lucide/vue";
import type { Component } from "vue";
import type { StepView } from "#shared/pipelines";
import { displayName, turnLabel } from "#shared/display-name";
import OperationLine from "@/components/views/OperationLine.vue";
import { formatClock, formatSeconds } from "@/lib/format";
import { countsText, stepRows, type StepRow } from "@/lib/pipeline-steps";

const props = defineProps<{
  steps: StepView[];
  stepsTruncated: boolean;
  turnTo: (turnRef: string) => string;
}>();

const rows = computed(() => stepRows(props.steps));
const rowKey = (s: StepView): string => `${s.traceId}:${s.spanId}`;
const open = ref(new Set<string>());
function toggle(key: string): void {
  const next = new Set(open.value);
  if (next.has(key)) next.delete(key);
  else next.add(key);
  open.value = next;
}
const uid = useId();
const detailId = (s: StepView): string => `step-detail-${uid}-${rowKey(s)}`;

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
  s.endedAt === null
    ? null
    : formatSeconds((Date.parse(s.endedAt) - Date.parse(s.startedAt)) / 1000);
/** `1 document → 50 chunks`; a side with nothing is left out. */
function flow(s: StepView): string {
  const from = countsText(s.inputs);
  const to = countsText(s.outputs);
  if (from === "" && to === "") return "";
  return `${from === "" ? "—" : from} → ${to === "" ? "—" : to}`;
}
const declared = (s: StepView): [string, string][] =>
  Object.entries(s.declared);
const indent = (r: StepRow): string => `${r.level * 16}px`;
</script>

<template>
  <div data-testid="pipeline-steps">
    <ol class="divide-y divide-border rounded-lg border border-border bg-card">
      <li
        v-for="r in rows"
        :key="rowKey(r.step)"
        data-testid="step-row"
        :data-status="r.step.status"
        :data-superseded="String(r.step.superseded)"
        :data-nested="String(r.nested)"
      >
        <button
          type="button"
          class="grid w-full grid-cols-[minmax(0,1fr)_1rem] items-center gap-x-3 gap-y-1 px-3 py-2.5 text-left outline-none hover:bg-accent/30 focus-visible:bg-accent/40 sm:grid-cols-[minmax(0,1fr)_5rem_4rem_minmax(0,16rem)_1rem] sm:px-4"
          :aria-expanded="open.has(rowKey(r.step))"
          :aria-controls="detailId(r.step)"
          data-testid="step-toggle"
          @click="toggle(rowKey(r.step))"
        >
          <span
            class="flex min-w-0 items-center gap-2"
            :style="{ paddingLeft: indent(r) }"
          >
            <component
              :is="lookOf(r.step).icon"
              :class="['size-4 shrink-0', lookOf(r.step).tone]"
              aria-hidden="true"
            />
            <span class="sr-only">{{ lookOf(r.step).word }}</span>
            <span
              :class="[
                'min-w-0 truncate',
                r.step.superseded ? 'text-muted-foreground' : 'font-medium',
              ]"
              data-testid="step-name"
              >{{ label(r.step) }}</span
            >
            <span
              v-if="r.step.attempt !== null"
              class="shrink-0 text-sm text-muted-foreground"
              >try {{ r.step.attempt }}</span
            >
            <span
              v-if="r.step.superseded"
              class="shrink-0 text-sm text-muted-foreground"
              >retried</span
            >
            <span
              v-else-if="r.step.status === 'failed'"
              class="shrink-0 text-sm text-destructive"
              >failed</span
            >
            <span v-if="r.nested" class="shrink-0 text-xs text-muted-foreground"
              >nested</span
            >
          </span>
          <span
            class="col-start-1 row-start-2 pl-6 text-sm text-muted-foreground tabular-nums sm:col-start-auto sm:row-start-auto sm:pl-0"
            >{{ formatClock(r.step.startedAt)
            }}<span class="sm:hidden"
              ><template v-if="duration(r.step)">
                · {{ duration(r.step) }}</template
              ></span
            ></span
          >
          <span
            class="hidden text-sm text-muted-foreground tabular-nums sm:block"
            >{{ duration(r.step) ?? "open" }}</span
          >
          <span
            class="col-start-1 row-start-3 min-w-0 truncate pl-6 text-sm tabular-nums sm:col-start-auto sm:row-start-auto sm:pl-0"
            data-testid="step-flow"
            >{{ flow(r.step)
            }}<span v-if="r.step.discarded > 0" class="text-muted-foreground">
              · {{ r.step.discarded }} discarded</span
            ></span
          >
          <ChevronRight
            :class="[
              'col-start-2 row-start-1 size-4 text-muted-foreground transition-transform sm:col-start-auto sm:row-start-auto',
              open.has(rowKey(r.step)) ? 'rotate-90' : '',
            ]"
            aria-hidden="true"
          />
        </button>
        <div
          v-if="open.has(rowKey(r.step))"
          :id="detailId(r.step)"
          class="flex flex-col gap-2 border-t border-dashed border-border bg-muted/30 px-3 py-3 text-sm sm:px-4 sm:pl-10"
          data-testid="step-detail"
        >
          <dl class="flex flex-wrap gap-x-5 gap-y-1">
            <div class="flex gap-1.5">
              <dt class="text-muted-foreground">Inputs</dt>
              <dd data-testid="step-inputs">
                {{ countsText(r.step.inputs) || "none" }}
              </dd>
            </div>
            <div class="flex gap-1.5">
              <dt class="text-muted-foreground">Outputs</dt>
              <dd data-testid="step-outputs">
                {{ countsText(r.step.outputs) || "none" }}
              </dd>
            </div>
            <div v-if="r.step.serviceName" class="flex gap-1.5">
              <dt class="text-muted-foreground">Writer</dt>
              <dd>{{ r.step.serviceName }}</dd>
            </div>
          </dl>
          <dl
            v-if="declared(r.step).length > 0"
            class="flex flex-wrap gap-x-4 gap-y-0.5 font-mono text-xs"
            data-testid="step-declared"
          >
            <div v-for="[k, v] in declared(r.step)" :key="k" class="flex gap-1">
              <dt class="text-muted-foreground">{{ k }}</dt>
              <dd>{{ v }}</dd>
            </div>
          </dl>
          <div v-if="r.step.notThroughCount > 0" data-testid="step-not-through">
            <p class="text-muted-foreground">Not through</p>
            <ul class="font-mono text-xs">
              <li
                v-for="n in r.step.notThrough"
                :key="`${n.kind}:${n.ref}:${n.versionLabel ?? ''}`"
                class="break-all"
                data-testid="step-not-through-input"
              >
                {{ n.kind === "" ? "value" : n.kind }} {{ n.ref
                }}<template v-if="n.versionLabel">
                  · {{ n.versionLabel }}</template
                >
              </li>
            </ul>
            <p
              v-if="r.step.notThroughCount > r.step.notThrough.length"
              class="text-xs text-muted-foreground"
            >
              +{{ r.step.notThroughCount - r.step.notThrough.length }} more not
              shown.
            </p>
          </div>
          <p
            v-if="r.step.turns.length > 0"
            class="flex flex-wrap gap-x-3 gap-y-1"
          >
            <span class="text-muted-foreground">Turns</span>
            <NuxtLink
              v-for="t in r.step.turns"
              :key="t.ref"
              :to="turnTo(t.ref)"
              class="text-primary underline-offset-2 hover:underline"
              data-testid="step-turn"
              >{{ turnLabel(t.seq)
              }}<template v-if="t.agentName">
                · {{ t.agentName }}</template
              ></NuxtLink
            >
          </p>
          <div v-if="r.step.calls.length > 0">
            <p class="text-muted-foreground">Calls</p>
            <ul class="divide-y divide-border/60" data-testid="step-calls">
              <OperationLine v-for="op in r.step.calls" :key="op.id" :op="op" />
            </ul>
            <p
              v-if="r.step.callsTruncated"
              class="text-xs text-muted-foreground"
            >
              Only the first calls are shown.
            </p>
          </div>
        </div>
      </li>
    </ol>
    <p
      v-if="stepsTruncated"
      class="mt-2 text-xs text-muted-foreground"
      data-testid="steps-truncated"
    >
      Only the first steps of a long run are shown.
    </p>
  </div>
</template>
