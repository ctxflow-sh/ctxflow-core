<script setup lang="ts">
/**
 * The retrieval of a turn with selection steps: the trail (searches, each step, delivered), then
 * what was delivered and, for each step, what it left out, the last step first.
 */
import { computed, ref, useId } from "vue";
import { Badge } from "@/components/ui/badge";
import ChunkRows from "@/components/views/ChunkRows.vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import type { CallRow, SelectionGroup, SelectionTrail } from "@/lib/turn-view";
import type { TextsOf } from "@/lib/turn-text";
import type { AnalyticsTextValue as TextValue } from "@/generated/api/types.gen";

const props = defineProps<{
  trail: SelectionTrail;
  /** The texts of the rows of a call; no call: a step named the items and no text is held. */
  textsOf: (
    call: CallRow | null,
  ) => TextsOf<Map<number, TextValue>> | undefined;
  /** Ref of a row open on load (deep link): its list opens too. */
  openChunk?: string | null;
}>();
defineEmits<{ chain: [call: CallRow, rank: number] }>();

/** A short list is open from the start; a longer one waits for the reader. */
const OPEN_UP_TO = 3;

const toggled = ref(new Map<string, boolean>());
function isOpen(group: SelectionGroup): boolean {
  return (
    toggled.value.get(group.id) ??
    (group.count <= OPEN_UP_TO ||
      group.parts.some((p) =>
        p.rows.some((r) => r.item.ref === props.openChunk),
      ))
  );
}
function toggle(group: SelectionGroup): void {
  toggled.value = new Map(toggled.value).set(group.id, !isOpen(group));
}

const uid = useId();
const listId = (id: string): string => `discarded-${uid}-${id}`;

const stops = computed(() => [
  ...props.trail.searches.map((s) => ({ ...s, testid: "search-stop" })),
  ...props.trail.steps.map((s) => ({ ...s, testid: "selection-step" })),
  { ...props.trail.delivered, testid: "delivered-stop" },
]);
</script>

<template>
  <div>
    <p
      v-for="w in trail.warnings"
      :key="w"
      class="px-3.5 pb-2 text-sm wrap-anywhere text-muted-foreground"
      data-testid="selection-warning"
    >
      {{ w }}
    </p>
    <ol
      class="grid grid-cols-2 gap-1.5 px-3.5 pb-3 sm:flex sm:flex-wrap sm:gap-x-0"
      aria-label="What each step left out"
      data-testid="selection-trail"
    >
      <li
        v-for="s in stops"
        :key="`${s.testid}-${s.id}`"
        class="min-w-0 rounded-lg border border-border px-3 py-1.5 last:bg-accent sm:-ml-px sm:rounded-none sm:first:ml-0 sm:first:rounded-l-lg sm:min-w-26 sm:last:rounded-r-lg"
        :data-testid="s.testid"
        :data-step="s.id"
      >
        <span
          :class="[
            'block text-lg leading-tight font-semibold tabular-nums',
            s.failed ? 'text-destructive' : '',
          ]"
          aria-hidden="true"
          data-testid="stop-figure"
          >{{ s.figure }}</span
        >
        <span class="block text-xs wrap-anywhere text-muted-foreground">{{
          s.label
        }}</span>
        <span class="sr-only">: {{ s.spoken }}</span>
      </li>
    </ol>

    <div
      id="context-list"
      class="[&>ol+ol]:-mt-px"
      data-testid="delivered-list"
    >
      <ChunkRows
        v-for="(g, i) in trail.kept"
        :key="i"
        :rows="g.rows"
        :default-open="openChunk ?? null"
        :texts="textsOf(g.call)"
        :chainable="g.call !== null"
        @chain="(rank) => g.call && $emit('chain', g.call, rank)"
      />
      <p
        v-if="trail.keptTruncated"
        class="border-b border-border px-3.5 py-2 text-xs text-muted-foreground"
        data-testid="delivered-truncated"
      >
        {{ trail.keptTruncated }}
      </p>
      <p
        v-if="trail.uncounted"
        class="border-b border-border px-3.5 py-2 text-xs text-muted-foreground"
        data-testid="uncounted-items"
      >
        {{ trail.uncounted }}
      </p>
      <p
        v-if="trail.nothingDelivered"
        class="border-y border-border px-3.5 py-2 text-sm text-muted-foreground"
        data-testid="nothing-delivered"
      >
        Nothing was delivered.
      </p>
    </div>

    <section
      v-for="g in trail.groups"
      :key="g.id"
      :aria-label="g.title"
      data-testid="selection-group"
      :data-step="g.id"
      :data-basis="g.basis"
      :data-status="g.status"
    >
      <div
        class="flex flex-wrap items-center gap-x-2.5 gap-y-1 border-b border-border bg-muted px-3.5 py-2 text-sm"
      >
        <h3 class="min-w-0 font-medium wrap-anywhere">{{ g.title }}</h3>
        <span
          v-if="g.detail"
          class="min-w-0 wrap-anywhere text-muted-foreground"
          data-testid="selection-detail"
          >{{ g.detail }}</span
        >
        <span
          v-if="g.basis === 'inferred'"
          class="inline-flex items-center gap-1"
        >
          <Badge
            variant="outline"
            class="text-muted-foreground"
            data-testid="selection-inferred"
            >Inferred</Badge
          >
          <InfoPopover
            label="Inferred"
            text="The step only said what it kept: what it left out is worked out from that."
            testid="selection-inferred-info"
          />
        </span>
        <p
          v-if="g.note"
          :class="[
            'basis-full wrap-anywhere',
            g.status === 'failed'
              ? 'text-destructive'
              : 'text-muted-foreground',
          ]"
          data-testid="selection-note"
        >
          {{ g.note }}
        </p>
        <button
          v-if="g.count > 0"
          type="button"
          class="ml-auto rounded-sm text-primary underline-offset-2 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50"
          :aria-expanded="isOpen(g)"
          :aria-controls="listId(g.id)"
          data-testid="discarded-toggle"
          @click="toggle(g)"
        >
          {{ isOpen(g) ? "Hide" : "Show" }} {{ g.countText }}
          <span class="sr-only">discarded by {{ g.name }}</span>
        </button>
      </div>
      <div v-if="g.count > 0" :id="listId(g.id)">
        <div v-if="isOpen(g)" data-testid="discarded-list">
          <ChunkRows
            v-for="(p, i) in g.parts"
            :key="i"
            discarded
            :rows="p.rows"
            :default-open="openChunk ?? null"
            :texts="textsOf(p.call)"
            :chainable="p.call !== null"
            @chain="(rank) => p.call && $emit('chain', p.call, rank)"
          />
          <p
            v-if="g.truncated"
            class="px-3.5 py-2 text-xs text-muted-foreground"
            data-testid="discarded-truncated"
          >
            Only the first {{ g.countText }} that were discarded are listed.
          </p>
        </div>
      </div>
    </section>
  </div>
</template>
