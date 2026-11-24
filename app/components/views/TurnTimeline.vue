<script setup lang="ts">
/**
 * Ordered steps of one turn: retrieval (chunks with score, provenance and usage), tool calls
 * (status, remote or local), and the answer. Message content is never stored, so the answer step
 * shows what is known about it (tokens, usage), not its text.
 */
import { Bot, CircleAlert, Database, Play, Wrench } from "@lucide/vue";
import type {
  ContextItemView,
  ToolCallView,
  TurnDetail,
} from "#shared/agent-read";
import ChunkList from "@/components/views/ChunkList.vue";
import UnavailableBanner, {
  type MissingSignal,
} from "@/components/views/UnavailableBanner.vue";
import MissingSignalGroups from "@/components/views/MissingSignalGroups.vue";
import { Badge } from "@/components/ui/badge";
import { groupMissing } from "@/lib/signals";

const props = defineProps<{
  /** The turn; `turn.usage` is null when S7 is absent. */
  turn: TurnDetail;
  /** Signals missing for each part, empty when the part is available. */
  missing: {
    tools: MissingSignal[];
    retrieval: MissingSignal[];
    usage: MissingSignal[];
    /** Source id and version of the chunks (S5); optional. */
    metadata?: MissingSignal[];
  };
  /** Fold the missing parts into one line per signal (unless every part is missing: banners). */
  grouped?: boolean;
}>();

/** The parts of the turn that miss a signal, one group per signal (R4 H10). */
const groups = computed(() => {
  if (props.grouped !== true) return [];
  const parts = [
    {
      code: "retrieval",
      label: "Retrieval and chunks",
      missing: props.missing.retrieval,
    },
    { code: "tools", label: "Tool calls", missing: props.missing.tools },
    {
      code: "usage",
      label: "Usage of the retrieved context",
      missing: props.missing.usage,
    },
  ];
  return parts.every((p) => p.missing.length > 0) ? [] : groupMissing(parts);
});
const hidden = computed(
  () => new Set(groups.value.flatMap((g) => g.items.map((i) => i.code))),
);

interface Step {
  /** The call, or its client side when it has a server twin. */
  call: ToolCallView;
  twin: ToolCallView | null;
  /** Items of the call: they come on either side of a pair (the side that has them). */
  items: ContextItemView[];
  truncated: boolean;
  /** The call is a retrieval (even one that returned nothing) or returned items. */
  retrieval: boolean;
}

/** Tool calls in order; the client and server calls of one pair are one step. */
const steps = computed<Step[]>(() => {
  const out: Step[] = [];
  for (const call of props.turn.toolCalls) {
    const prior =
      call.pairId === null
        ? undefined
        : out.find((s) => s.call.pairId === call.pairId);
    if (prior) {
      prior.twin = call;
      continue;
    }
    out.push({
      call,
      twin: null,
      items: [],
      truncated: false,
      retrieval: false,
    });
  }
  return out.map((s) => {
    const withItems =
      s.call.contextItems.length > 0 || s.twin === null ? s.call : s.twin;
    return {
      ...s,
      items: withItems.contextItems,
      truncated: withItems.contextItemsTruncated,
      retrieval:
        withItems.contextItems.length > 0 ||
        s.call.kind === "retrieval" ||
        s.twin?.kind === "retrieval",
    };
  });
});

/** A pair is remote: a client call with a server twin. */
function isRemote(s: Step): boolean {
  return s.call.pairId !== null;
}

/** The step failed when any of its sides has status error. */
function failed(s: Step): boolean {
  return s.call.status === "error" || s.twin?.status === "error";
}

const usage = computed(() => props.turn.usage);
/** The turn has assessments but not all report every retrieval: verdicts may change. */
const provisional = computed(
  () =>
    usage.value !== null &&
    usage.value.assessments > 0 &&
    !usage.value.complete,
);
const usedCount = computed(
  () => usage.value?.items.filter((i) => i.used).length ?? 0,
);
const scored = computed(() => usage.value?.items.length ?? 0);
const retrievedCount = computed(() =>
  steps.value.reduce((n, s) => n + s.items.length, 0),
);
</script>

<template>
  <ol class="relative flex flex-col gap-4" data-testid="timeline">
    <span
      class="absolute top-3 bottom-3 left-[15px] w-px bg-border"
      aria-hidden="true"
    />

    <li
      class="relative flex gap-4"
      data-testid="timeline-step"
      data-step-kind="start"
    >
      <span
        class="z-10 grid size-8 shrink-0 place-items-center rounded-full border border-border bg-background"
      >
        <Play class="size-3.5 text-muted-foreground" />
      </span>
      <div class="flex min-h-8 items-center gap-2 text-sm">
        <span
          class="font-mono text-[11px] tracking-widest text-muted-foreground uppercase"
          >Turn {{ turn.seq ?? turn.id }} starts</span
        >
        <span class="text-muted-foreground"
          >· the user message (content is never stored)</span
        >
      </div>
    </li>

    <li
      v-for="s in steps"
      :key="s.call.id"
      class="relative flex gap-4"
      data-testid="timeline-step"
      :data-step-kind="s.retrieval ? 'retrieval' : 'tool'"
      :data-status="failed(s) ? 'error' : 'ok'"
    >
      <span
        :class="[
          'z-10 grid size-8 shrink-0 place-items-center rounded-full border bg-background',
          failed(s)
            ? 'border-destructive text-destructive'
            : 'border-brand-aqua text-brand-aqua',
        ]"
      >
        <Database v-if="s.retrieval" class="size-3.5" />
        <Wrench v-else class="size-3.5" />
      </span>
      <div class="min-w-0 flex-1">
        <div class="flex min-h-8 flex-wrap items-center gap-2">
          <span
            class="font-mono text-[11px] tracking-widest text-muted-foreground uppercase"
            >{{ s.retrieval ? "Retrieval" : "Tool call" }}</span
          >
          <code class="font-mono text-sm font-medium">{{
            s.call.toolName
          }}</code>
          <Badge
            variant="outline"
            :title="
              isRemote(s)
                ? 'Remote: the call crossed a process boundary; the client and the server span are one step.'
                : 'Local: the tool ran inside the agent process; there is no server span.'
            "
            data-testid="step-locality"
            >{{ isRemote(s) ? "remote · client + server" : "local" }}</Badge
          >
          <Badge
            :variant="failed(s) ? 'destructive' : 'soft'"
            data-testid="step-status"
            >{{ failed(s) ? "error" : "ok" }}</Badge
          >
          <span v-if="s.retrieval" class="text-xs text-muted-foreground">
            {{ s.items.length }} chunks
          </span>
        </div>
        <p
          v-if="failed(s)"
          class="mt-1 flex items-center gap-1.5 text-[13px] text-destructive"
          data-testid="step-failed-note"
        >
          <CircleAlert class="size-3.5" /> This call ended with status error. It
          counts as an omission of this turn.
        </p>
        <div v-if="s.retrieval" class="mt-2">
          <ChunkList
            :items="s.items"
            :usage="usage?.items ?? null"
            :provisional="provisional"
          />
        </div>
        <p
          v-if="s.truncated"
          class="mt-2 text-xs text-muted-foreground"
          data-testid="chunks-truncated"
        >
          Only the first {{ s.items.length }} chunks are shown.
        </p>
        <p
          v-if="s.retrieval && usage === null"
          class="mt-2 text-xs text-muted-foreground"
          data-testid="usage-unavailable-note"
        >
          Usage column hidden: needs
          {{
            missing.usage
              .map((m) => `${m.signal} ${m.name} (${m.unlockedBy})`)
              .join(", ")
          }}.
        </p>
        <p
          v-if="s.retrieval && (missing.metadata?.length ?? 0) > 0"
          class="mt-2 text-xs text-muted-foreground"
          data-testid="metadata-unavailable-note"
        >
          Source and version of the chunks not available: needs
          {{
            (missing.metadata ?? [])
              .map((m) => `${m.signal} ${m.name} (${m.unlockedBy})`)
              .join(", ")
          }}.
        </p>
      </div>
    </li>

    <li
      v-if="groups.length > 0"
      class="relative flex gap-4"
      data-testid="timeline-step"
      data-step-kind="not-available"
    >
      <span class="size-8 shrink-0" aria-hidden="true" />
      <div class="min-w-0 flex-1">
        <MissingSignalGroups
          :groups="groups"
          noun="steps"
          part="steps"
          testid="group-turn-steps"
        />
      </div>
    </li>
    <li
      v-if="missing.retrieval.length > 0 && !hidden.has('retrieval')"
      class="relative flex gap-4"
      data-testid="timeline-step"
      data-step-kind="unavailable"
    >
      <span
        class="z-10 grid size-8 shrink-0 place-items-center rounded-full border border-dashed border-warning bg-background"
      >
        <Database class="size-3.5 text-warning" />
      </span>
      <div class="min-w-0 flex-1">
        <UnavailableBanner
          what="Retrieval and chunks"
          :missing="missing.retrieval"
          testid="unavailable-retrieval"
        />
      </div>
    </li>
    <li
      v-if="missing.tools.length > 0 && !hidden.has('tools')"
      class="relative flex gap-4"
      data-testid="timeline-step"
      data-step-kind="unavailable"
    >
      <span
        class="z-10 grid size-8 shrink-0 place-items-center rounded-full border border-dashed border-warning bg-background"
      >
        <Wrench class="size-3.5 text-warning" />
      </span>
      <div class="min-w-0 flex-1">
        <UnavailableBanner
          what="Tool calls"
          :missing="missing.tools"
          testid="unavailable-tools"
        />
      </div>
    </li>

    <li
      class="relative flex gap-4"
      data-testid="timeline-step"
      data-step-kind="answer"
    >
      <span
        class="z-10 grid size-8 shrink-0 place-items-center rounded-full border border-brand-aqua bg-brand-aqua text-primary-foreground shadow-glow"
      >
        <Bot class="size-3.5" />
      </span>
      <div class="min-w-0 flex-1">
        <div class="flex min-h-8 flex-wrap items-center gap-2">
          <span
            class="font-mono text-[11px] tracking-widest text-muted-foreground uppercase"
            >Answer</span
          >
          <span class="text-sm text-muted-foreground tabular-nums"
            >{{ turn.tokensOut ?? "n/a" }} tokens ·
            {{ turn.model ?? "model unknown" }}</span
          >
        </div>
        <div
          v-if="usage !== null"
          class="mt-1 rounded-lg border border-border bg-card p-3"
          data-testid="answer-usage"
        >
          <p
            v-if="scored === 0"
            class="text-sm"
            data-testid="answer-usage-summary"
          >
            {{
              usage.assessments === 0
                ? "This turn was not assessed."
                : "No retrieved chunk of this turn was scored."
            }}
          </p>
          <p v-else class="text-sm" data-testid="answer-usage-summary">
            Overlap detected for
            <strong class="tabular-nums">{{ usedCount }}</strong> of
            <strong class="tabular-nums">{{ scored }}</strong> scored chunks
            <span class="text-muted-foreground"
              >({{ retrievedCount }} retrieved)</span
            >
          </p>
          <div class="mt-2 flex gap-1" aria-hidden="true">
            <span
              v-for="i in usage.items"
              :key="i.ref"
              :class="[
                'h-1.5 flex-1 rounded-full',
                i.used ? 'bg-primary' : 'bg-muted-foreground/30',
              ]"
            />
          </div>
          <p class="mt-2 text-xs text-muted-foreground">
            Method
            <code class="font-mono">{{ usage.method }}</code> (3-grams<template
              v-if="usage.threshold !== null"
              >, threshold {{ usage.threshold }}</template
            >). "No overlap detected" is not proof that the agent ignored a
            chunk: the precision against human judgment is unknown.
            <span
              v-if="provisional"
              class="text-warning"
              data-testid="usage-incomplete"
            >
              The assessment is incomplete for this turn: the verdicts are
              provisional, and M8 and the omissions leave this turn out.
            </span>
          </p>
        </div>
        <UnavailableBanner
          v-else-if="!hidden.has('usage')"
          class="mt-1"
          what="Usage of the retrieved context"
          :missing="missing.usage"
          testid="unavailable-usage"
        />
      </div>
    </li>
  </ol>
</template>
