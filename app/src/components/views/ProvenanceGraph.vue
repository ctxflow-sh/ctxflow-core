<script setup lang="ts">
/**
 * The provenance graph: artifacts, the steps that made them and the turns that
 * received them, on the shared canvas. Confidence is a stroke (solid declared, dashed matched, dotted
 * not observed) with a label, a state is an icon and a word: never colour alone. The steps list below
 * is the text equivalent and the detail of the selected node sits between. It only shows the graph it
 * is given; reading it, the depth and the opened groups are the owner's (`useProvenanceGraph`).
 */
import { ref, computed, watch } from "vue";
import { RouterLink } from "vue-router";
import {
  CircleCheck,
  CircleHelp,
  CircleX,
  Database,
  FileClock,
  Hourglass,
  MessagesSquare,
  Split,
  Trash2,
  Undo2,
} from "@lucide/vue";
import { useMediaQuery, useMounted } from "@vueuse/core";
import type { Component } from "vue";
import {
  LINK_REASON_TEXT,
  type ProvenanceGraph,
  type StepNode,
  type VersionState,
} from "#shared/provenance";
import CopyId from "@/components/app/CopyId.vue";
import LazyFlowCanvas from "@/components/views/LazyFlowCanvas.vue";
import { Button } from "@/components/ui/button";
import { useMovedLayout } from "@/composables/useMovedLayout";
import { formatDateTime } from "@/lib/format";
import { moveNodes } from "@/lib/graph-layout";
import {
  artifactName,
  artifactVersion,
  COLUMN_PITCH,
  layoutProvenance,
  projectProvenance,
  type ProvEdge,
  type ProvNode,
  type ProvState,
} from "@/lib/provenance-graph";
import { TONE_TEXT } from "@/lib/state-tone";
import { displayName } from "#shared/display-name";
import type { useProvenanceGraph } from "@/composables/useProvenanceGraph";

const props = defineProps<{
  graph: ProvenanceGraph;
  /** Path of a turn page and of a run page. */
  turnTo: (turnRef: string) => string;
  runTo: (runRef: string) => string;
  /** The reader's moves over the graph (depth, groups, re-centring): the owner reads, this only asks. */
  chain: ReturnType<typeof useProvenanceGraph>;
}>();

/** Phone width (Tailwind `sm`): the graph turns vertical. Only once mounted, so SSR and the first render agree. */
const mounted = useMounted();
const phoneQuery = useMediaQuery("(max-width: 639px)");
const orientation = computed(() =>
  mounted.value && phoneQuery.value ? "vertical" : "horizontal",
);
const model = computed(() => projectProvenance(props.graph));
/** Smallest zoom of the first view: the chain starts at its first node, top left, and is panned from there. */
const FIT_MIN_ZOOM = 0.8;
/** The canvas takes the height of the chain, between the least and half of the window. */
const HEIGHT = { min: 176, maxViewport: 0.5 } as const;
const {
  build,
  onMove,
  reset: resetMoves,
  moved,
} = useMovedLayout<ProvNode, ProvEdge>(
  () => layoutProvenance(model.value, orientation.value),
  (layout, places) => moveNodes(layout, places, COLUMN_PITCH),
  [model, orientation],
);

const ICON: Record<ProvState, Component> = {
  current: CircleCheck,
  replaced: FileClock,
  deleted: Trash2,
  unknown: CircleHelp,
  ambiguous: Split,
  ok: CircleCheck,
  failed: CircleX,
  retried: Undo2,
  open: Hourglass,
  turn: MessagesSquare,
};
const LOOK: Record<ProvState, string> = {
  current: "border-success/60",
  replaced:
    "border-warning bg-warning/5 shadow-[0_0_0_2px_var(--card),0_0_0_3px_var(--warning)]",
  deleted:
    "border-warning bg-warning/5 shadow-[0_0_0_2px_var(--card),0_0_0_3px_var(--warning)]",
  unknown: "border-dashed border-muted-foreground/50",
  ambiguous: "border-dashed border-muted-foreground/70",
  ok: "border-border",
  failed: "border-destructive bg-destructive/5",
  retried: "border-border",
  open: "border-border",
  turn: "border-border",
};
/** Steps are pills. */
const look = (n: ProvNode): string =>
  `${LOOK[n.state]} ${n.kind === "step" ? "rounded-full!" : ""}`;
const iconOf = (n: ProvNode): Component => ICON[n.state];

function edgeClass(e: ProvEdge): string {
  const s = e.source;
  if (s.ended === "failed") return "stroke-destructive";
  if (s.confidence === "unobserved") return "stroke-muted-foreground/70";
  if (s.confidence === "matched" || s.match === "ambiguous")
    return "stroke-muted-foreground/70 [stroke-dasharray:6_4]";
  return "stroke-muted-foreground/70";
}
const edgeAttrs = (e: ProvEdge) => ({
  "data-kind": e.source.kind,
  "data-confidence": e.source.confidence ?? undefined,
  "data-ended": e.source.ended ?? undefined,
  "data-loop": e.loop ? "true" : undefined,
});
const nodeAttrs = (n: ProvNode) => ({
  "data-superseded":
    n.source.type === "step" ? String(n.source.superseded) : undefined,
});

/** The node whose facts the detail shows: the start until the reader picks another. */
const picked = ref<string | null>(null);
const selected = computed(
  () =>
    model.value.nodes.find((n) => n.id === picked.value) ??
    model.value.nodes.find((n) => n.start) ??
    null,
);
/** A turn node is a link to its page; the other nodes act on press. */
const hrefOf = (n: ProvNode): string | undefined =>
  n.source.type === "turn" ? props.turnTo(n.source.turnRef) : undefined;
function press(n: ProvNode): void {
  if (n.source.type === "group") expandGroup(n.source.groupKey);
  else picked.value = n.id;
}
const pressable = (): boolean => true;

const canvas = ref<{ focusNode: (id: string) => Promise<void> } | null>(null);
/** The group the reader opened: when its members arrive, the focus goes to the first one (design 5). */
let opening: string | null = null;
function expandGroup(key: string): void {
  opening = key;
  props.chain.expand(key);
}
/** The first member of the group `key` the graph shows (its order is the graph's), else null. */
function firstMember(graph: ProvenanceGraph, key: string): string | null {
  const [anchor = "", side = "", kind = ""] = key.split("|");
  const ids = new Set(
    graph.edges.flatMap((e) => {
      if (key.startsWith("turns|"))
        return e.kind === "consumption" && e.from === key.slice(6)
          ? [e.to]
          : [];
      if (side === "out" && e.from === anchor) return [e.to];
      if (side === "in" && e.to === anchor) return [e.from];
      return [];
    }),
  );
  return (
    graph.nodes.find(
      (n) =>
        ids.has(n.id) &&
        (n.type === "turn" || (n.type === "artifact" && n.kind === kind)),
    )?.id ?? null
  );
}
watch(
  () => props.graph,
  (graph) => {
    if (opening === null) return;
    const key = opening;
    opening = null;
    void canvas.value?.focusNode(firstMember(graph, key) ?? `group:${key}`);
  },
);
const expandedOf = (n: ProvNode): boolean | undefined =>
  n.kind === "group" ? false : undefined;

/** The id of a step node the graph shows; null for a step that is not in it. */
const newerStep = (id: string | null): string | null =>
  id !== null && props.graph.nodes.some((n) => n.id === id) ? id : null;

const steps = computed(() =>
  props.graph.nodes
    .filter((n): n is StepNode => n.type === "step")
    .sort((a, b) => a.startedAt.localeCompare(b.startedAt)),
);
function stepWord(s: StepNode): string {
  if (s.status === "ok") return "ok";
  return s.superseded ? "failed · retried" : "failed";
}
const stepLabel = (s: StepNode): string =>
  displayName({ kind: "step", name: s.name }).label;

const STATE_SENTENCE: Record<VersionState, string> = {
  current: "This version is the current one.",
  replaced: "A newer version replaced it.",
  deleted: "The artifact was deleted.",
  unknown: "The state of this version is not known.",
};
const declaredEntries = (s: StepNode): [string, string][] =>
  Object.entries(s.declared);
const bounds = computed(() => props.graph.bounds);
const hidden = computed(
  () => bounds.value.nodesCut > 0 || bounds.value.hopsCut,
);
const hasLoop = computed(() => model.value.edges.some((e) => e.loop));
</script>

<template>
  <section class="flex flex-col gap-3" data-testid="provenance-graph-section">
    <p class="text-sm text-muted-foreground" data-testid="provenance-summary">
      {{ model.summary }}
    </p>

    <LazyFlowCanvas
      ref="canvas"
      :build="build"
      :label="`Provenance chain: ${model.summary}`"
      testid="provenance-graph"
      :fit-min-zoom="FIT_MIN_ZOOM"
      :height="HEIGHT"
      scrolls-page
      controls
      :minimap="orientation === 'horizontal'"
      background
      arrows
      draggable
      :moved="moved"
      :pressable="pressable"
      :look="look"
      :href-of="hrefOf"
      :expanded-of="expandedOf"
      :edge-class="edgeClass"
      :edge-attrs="edgeAttrs"
      :node-attrs="nodeAttrs"
      label-class="text-muted-foreground"
      @press="press"
      @move="onMove"
      @reset-layout="resetMoves"
    >
      <template #node="{ node: n }">
        <span class="flex min-w-0 items-center gap-1.5 text-xs sm:text-sm">
          <component
            :is="iconOf(n)"
            :class="['size-3.5 shrink-0', TONE_TEXT[n.tone]]"
            aria-hidden="true"
          />
          <Database
            v-if="n.record"
            class="size-3.5 shrink-0 text-muted-foreground"
            aria-hidden="true"
          />
          <span
            :class="[
              'min-w-0 truncate',
              n.state === 'retried' ? 'text-muted-foreground' : '',
            ]"
            aria-hidden="true"
            >{{ n.label }}</span
          >
        </span>
        <span
          v-if="n.sub"
          class="min-w-0 truncate text-xs text-muted-foreground"
          aria-hidden="true"
          >{{ n.sub }}</span
        >
      </template>
    </LazyFlowCanvas>

    <ul
      class="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground"
      data-testid="provenance-legend"
    >
      <li class="flex items-center gap-1.5">
        <svg class="h-2 w-6" aria-hidden="true">
          <line
            x1="0"
            y1="4"
            x2="24"
            y2="4"
            class="stroke-muted-foreground"
            stroke-width="2"
          /></svg
        >declared
      </li>
      <li class="flex items-center gap-1.5">
        <svg class="h-2 w-6" aria-hidden="true">
          <line
            x1="0"
            y1="4"
            x2="24"
            y2="4"
            class="stroke-muted-foreground"
            stroke-width="2"
            stroke-dasharray="6 4"
          /></svg
        >matched
      </li>
      <li class="flex items-center gap-1.5">
        <svg class="h-2 w-6" aria-hidden="true">
          <line
            x1="0"
            y1="4"
            x2="24"
            y2="4"
            class="stroke-muted-foreground"
            stroke-width="2"
            stroke-dasharray="2 5"
            stroke-linecap="round"
          /></svg
        >not observed
      </li>
      <li class="flex items-center gap-1.5">
        <span class="size-3 rounded-sm border border-success/60" />current
      </li>
      <li class="flex items-center gap-1.5">
        <span
          class="size-3 rounded-sm border border-warning shadow-[0_0_0_1px_var(--card),0_0_0_2px_var(--warning)]"
        />replaced or deleted
      </li>
      <li class="flex items-center gap-1.5">
        <span
          class="size-3 rounded-sm border border-dashed border-muted-foreground/60"
        />unknown or unclear
      </li>
      <li
        v-if="hasLoop"
        class="flex items-center gap-1.5"
        data-testid="provenance-loop-note"
      >
        A line that loops back, under or over two nodes: the step wrote the
        version it took.
      </li>
    </ul>

    <div
      class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground"
      data-testid="provenance-bounds"
    >
      <span class="tabular-nums"
        >Showing up to {{ bounds.depth }} steps from the start</span
      >
      <Button
        v-if="bounds.depthReached && chain.canDeeper.value"
        variant="outline"
        size="sm"
        data-testid="provenance-deeper"
        @click="chain.deeper()"
        >Show more</Button
      >
      <span v-if="hidden" data-testid="provenance-cut"
        >+{{ bounds.nodesCut }} more not shown{{
          bounds.hopsCut ? " (the walk was cut)" : ""
        }}</span
      >
      <Button
        v-if="chain.expandedCount.value > 0"
        variant="outline"
        size="sm"
        data-testid="provenance-collapse"
        @click="chain.collapseAll()"
        >Collapse groups</Button
      >
      <Button
        v-if="chain.moved.value"
        variant="outline"
        size="sm"
        data-testid="provenance-back"
        @click="chain.back()"
        >Back to the start</Button
      >
    </div>

    <div
      v-if="
        selected &&
        selected.source.type !== 'turn' &&
        selected.source.type !== 'group'
      "
      class="rounded-lg border border-border bg-muted/30 p-3 text-sm"
      data-testid="provenance-detail"
      :data-node-id="selected.id"
    >
      <template v-if="selected.source.type === 'artifact'">
        <p class="font-medium" data-testid="provenance-detail-name">
          {{ artifactName(selected.source) }}
        </p>
        <p class="mt-1 text-muted-foreground">
          {{ selected.source.kind === "" ? "value" : selected.source.kind }}
          <template v-if="artifactVersion(selected.source)">
            · version {{ artifactVersion(selected.source) }}</template
          >
          <template v-if="selected.source.firstSeenAt">
            · first seen
            {{ formatDateTime(selected.source.firstSeenAt) }}</template
          >
          <template v-if="selected.source.namespaces.length > 0">
            · writer {{ selected.source.namespaces.join(", ") }}</template
          >
        </p>
        <p class="mt-1" data-testid="provenance-detail-state">
          {{
            selected.source.ambiguous
              ? "The id matches several declared artifacts."
              : STATE_SENTENCE[selected.source.versionState]
          }}
        </p>
        <p
          v-if="selected.source.atRead"
          class="mt-1"
          data-testid="provenance-detail-at-read"
          :data-state="selected.source.atRead.state"
        >
          <span class="text-muted-foreground">At the read:</span>
          {{ selected.source.atRead.state }} ·
          {{ LINK_REASON_TEXT[selected.source.atRead.reason]
          }}<template v-if="selected.source.atRead.newerVersionLabel">
            (version {{ selected.source.atRead.newerVersionLabel }})</template
          ><template v-if="selected.source.atRead.newerAt">
            · {{ formatDateTime(selected.source.atRead.newerAt) }}</template
          >
          <Button
            v-if="newerStep(selected.source.atRead.newerStepId)"
            variant="link"
            size="sm"
            class="h-auto p-0 pl-1"
            data-testid="provenance-show-newer-step"
            @click="picked = selected.source.atRead.newerStepId"
            >Show step</Button
          >
        </p>
        <p
          v-if="selected.source.plain !== 'value_hash'"
          class="mt-1 flex items-center gap-1.5 text-xs text-muted-foreground"
        >
          Id
          <CopyId
            :value="selected.source.ref"
            label="artifact id"
            testid="provenance-artifact-id"
          />
        </p>
        <div class="mt-2 flex flex-wrap gap-2">
          <Button
            variant="outline"
            size="sm"
            data-testid="provenance-backward"
            @click="chain.recentre(selected.source, 'backward')"
            >Where it came from</Button
          >
          <Button
            variant="outline"
            size="sm"
            data-testid="provenance-forward"
            @click="chain.recentre(selected.source, 'forward')"
            >What came of it</Button
          >
        </div>
      </template>
      <template v-else-if="selected.source.type === 'step'">
        <p class="font-medium" data-testid="provenance-detail-name">
          Step {{ stepLabel(selected.source) }}
        </p>
        <p class="mt-1 text-muted-foreground">
          {{ stepWord(selected.source) }}
          <template v-if="selected.source.attempt !== null"
            >· try {{ selected.source.attempt }}</template
          >
          · {{ formatDateTime(selected.source.startedAt) }}
          <template v-if="selected.source.serviceName"
            >· writer {{ selected.source.serviceName }}</template
          >
        </p>
        <dl
          v-if="declaredEntries(selected.source).length > 0"
          class="mt-1 flex flex-wrap gap-x-4 gap-y-0.5 font-mono text-xs"
        >
          <div
            v-for="[k, v] in declaredEntries(selected.source)"
            :key="k"
            class="flex gap-1"
          >
            <dt class="text-muted-foreground">{{ k }}</dt>
            <dd>{{ v }}</dd>
          </div>
        </dl>
        <RouterLink
          v-if="selected.source.runRef"
          :to="runTo(selected.source.runRef)"
          class="mt-2 inline-block text-primary underline-offset-2 hover:underline"
          data-testid="provenance-open-run"
          >Open run →</RouterLink
        >
      </template>
    </div>

    <ol
      v-if="steps.length > 0"
      class="divide-y divide-border rounded-lg border border-border bg-card text-sm"
      data-testid="provenance-steps"
    >
      <li
        v-for="(s, i) in steps"
        :key="s.id"
        class="flex flex-wrap items-baseline gap-x-3 gap-y-0.5 px-3 py-2"
        data-testid="provenance-step"
        :data-status="s.status"
        :data-superseded="String(s.superseded)"
      >
        <span class="text-muted-foreground tabular-nums">{{ i + 1 }}</span>
        <span class="font-medium">{{ stepLabel(s) }}</span>
        <span
          :class="
            s.status === 'ok' || s.superseded
              ? 'text-muted-foreground'
              : 'text-destructive'
          "
          >{{ stepWord(s) }}</span
        >
        <span v-if="s.serviceName" class="text-muted-foreground">{{
          s.serviceName
        }}</span>
        <span class="text-xs text-muted-foreground">{{
          formatDateTime(s.startedAt)
        }}</span>
      </li>
    </ol>
  </section>
</template>
