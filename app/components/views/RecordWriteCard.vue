<script setup lang="ts">
/**
 * One write of a record (version history): its version, time, writer and outcome, the turn and tool
 * when the write ran in a turn, the call above it, the step chain around it (`data.write` between its
 * enclosing steps and the steps under it) and the links to its span and to the lineage of the version.
 */
import { ChevronRight, CircleCheck, CircleX } from "@lucide/vue";
import type { RecordWrite } from "#shared/record-detail";
import { displayName, turnLabel } from "#shared/display-name";
import OperationLine from "@/components/views/OperationLine.vue";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { formatDateTime } from "@/lib/format";
import { spanTo } from "@/lib/trace-links";
import { writtenVersion } from "@/lib/turn-view";

const pathOf = useEnvPathOf();
const props = defineProps<{ write: RecordWrite }>();

/** The chain left to right: the enclosing steps, the write itself, the steps under it. */
const chain = computed(() => {
  const step = (x: RecordWrite["stepsAbove"][number]) => ({
    key: x.span.spanRef,
    label: displayName({ kind: "step", name: x.name }).label,
    attempt: x.attempt,
    failed: x.status === "failed",
    own: false,
  });
  return [
    ...props.write.stepsAbove.map(step),
    {
      key: "write",
      label: "Write",
      attempt: null,
      failed: props.write.status === "failed",
      own: true,
    },
    ...props.write.stepsBelow.map(step),
  ];
});
defineEmits<{ lineage: [] }>();
</script>

<template>
  <li
    class="flex flex-col gap-2 rounded-lg border border-border bg-card p-4"
    data-testid="record-write-card"
    :data-version="write.version ?? ''"
    :data-status="write.status ?? 'unknown'"
  >
    <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
      <Badge
        variant="outline"
        class="font-mono tabular-nums"
        data-testid="write-version"
        >{{ writtenVersion(write.version) ?? "no version" }}</Badge
      >
      <span class="text-sm" data-testid="write-time">{{
        formatDateTime(write.writtenAt)
      }}</span>
      <span class="text-sm text-muted-foreground" data-testid="write-writer"
        >by {{ write.writer }}</span
      >
      <span
        v-if="write.status !== null"
        :class="[
          'inline-flex items-center gap-1 text-sm',
          write.status === 'ok' ? 'text-success' : 'text-destructive',
        ]"
        data-testid="write-status"
      >
        <component
          :is="write.status === 'ok' ? CircleCheck : CircleX"
          class="size-4"
          aria-hidden="true"
        />
        {{ write.status }}
      </span>
      <span class="ml-auto flex items-center gap-2">
        <NuxtLink
          v-if="write.span !== null"
          :to="spanTo(pathOf, write.span)"
          class="text-xs text-primary underline-offset-2 hover:underline"
          data-testid="write-span-link"
          >Trace</NuxtLink
        >
        <Button
          variant="outline"
          size="sm"
          data-testid="write-lineage"
          @click="$emit('lineage')"
          >Lineage</Button
        >
      </span>
    </div>

    <p
      v-if="write.turn !== null"
      class="text-sm text-muted-foreground"
      data-testid="write-turn"
    >
      In
      <NuxtLink
        :to="pathOf(`turns/${write.turn.ref}`)"
        class="text-primary underline-offset-2 hover:underline"
        data-testid="write-turn-link"
        >{{ turnLabel(write.turn.seq) }}</NuxtLink><template
        v-if="write.turn.tool !== null"
        >, tool
        <span class="text-foreground">{{ write.turn.tool }}</span></template
      ><template v-else>, outside a tool</template>
    </p>

    <div v-if="write.call !== null" data-testid="write-call">
      <p class="text-xs text-muted-foreground">Called from</p>
      <ul>
        <OperationLine :op="write.call" />
      </ul>
    </div>

    <div
      v-if="write.stepsAbove.length > 0 || write.stepsBelow.length > 0"
      data-testid="write-steps"
    >
      <p class="mb-1 text-xs text-muted-foreground">Steps</p>
      <ol class="flex flex-wrap items-center gap-y-1 text-sm">
        <li
          v-for="(s, i) in chain"
          :key="s.key"
          class="inline-flex items-center"
        >
          <span
            :class="[
              'inline-flex items-center gap-1 rounded-md border px-2 py-0.5',
              s.own
                ? 'border-primary/50 bg-primary/10 font-medium'
                : 'border-border',
              s.failed ? 'text-destructive' : '',
            ]"
            :data-testid="s.own ? 'write-step-self' : 'write-step'"
          >
            {{ s.label }}
            <span
              v-if="s.attempt !== null"
              class="text-xs text-muted-foreground"
              >attempt {{ s.attempt }}</span
            >
          </span>
          <ChevronRight
            v-if="i < chain.length - 1"
            class="mx-1 size-3.5 text-muted-foreground"
            aria-hidden="true"
          />
        </li>
      </ol>
    </div>
  </li>
</template>
