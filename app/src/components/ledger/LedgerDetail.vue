<script setup lang="ts">
/**
 * The body of the detail of one ledger event: title, links, facts (hashes with their neighbours) and
 * the payload. `event` is undefined while it loads and null when it cannot be read.
 */
import { ExternalLink, Link as LinkIcon } from "@lucide/vue";
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { formatTimestampMs } from "#shared/format-time";
import LedgerCopyButton from "@/components/ledger/LedgerCopyButton.vue";
import LedgerHash from "@/components/ledger/LedgerHash.vue";
import LedgerNeighbourState from "@/components/ledger/LedgerNeighbourState.vue";
import LedgerKindGlyph from "@/components/ledger/LedgerKindGlyph.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { KIND_TITLE, highlightJson } from "@/lib/ledger";
import { spanTo, type PathOf } from "@/lib/trace-links";
import { copyText } from "@/lib/clipboard";
import type {
  LedgerEventBody,
  LedgerFloorBody,
  LedgerHeadBody,
} from "@/generated/api/types.gen";

const props = defineProps<{
  /** The `seq` that is open. */
  seq: number;
  event: LedgerEventBody | null | undefined;
  /** The read failed for a reason other than "cannot be read". */
  failed: boolean;
  /** Null while the page of the table has not loaded (the detail does not wait for it). */
  head: LedgerHeadBody | null;
  floor: LedgerFloorBody | null;
  /** The event where the last verification found the chain broken. */
  brokenSeq?: number | null;
  /** The `seq` the "Open previous" and "Open next" links go to. */
  prevSeq: number;
  nextSeq: number;
  /** What the search for a neighbour is doing, to say so under its link. */
  neighbour: {
    dir: "prev" | "next";
    status: "loading" | "missing" | "error";
  } | null;
  pathOf: PathOf;
  /** The link of the event, for "Copy link". */
  link: string;
}>();
defineEmits<{
  openPrev: [];
  openNext: [];
  goHead: [];
  retry: [];
}>();

const isHead = computed(
  () => props.head !== null && props.event?.seq === props.head.seq,
);
/** The previous hash is the stored floor's: that event was removed. */
const prevIsFloor = computed(
  () => props.floor !== null && props.event?.seq === props.floor.seq + 1,
);
const traceLink = computed(() => {
  const e = props.event;
  return e?.traceRef != null && e.spanRef != null
    ? spanTo(props.pathOf, { traceRef: e.traceRef, spanRef: e.spanRef })
    : null;
});
const tokens = computed(() =>
  props.event === undefined || props.event === null || props.event.redacted
    ? []
    : highlightJson(props.event.payload),
);
const compact = computed(() =>
  props.event ? JSON.stringify(props.event.payload) : "",
);
/** Why the event cannot be read, from what the page knows. */
const reason = computed(() => {
  if (props.head !== null && props.seq > props.head.seq)
    return "The chain has no event with this seq yet.";
  if (props.floor !== null && props.seq <= props.floor.seq)
    return `It is at or below the stored floor (seq ${props.floor.seq}): the retention removed it.`;
  return "It may be older than the retention period, or its trace may be hidden by a pending end-user erasure.";
});
const TOKEN_CLASS: Record<string, string> = {
  key: "text-primary dark:text-accent-foreground",
  string: "text-foreground",
  number: "text-warning",
  literal: "text-warning",
  punct: "text-muted-foreground",
  space: "",
};
</script>

<template>
  <div v-if="failed" class="p-3" data-testid="ledger-detail-error">
    <ViewError what="this event" @retry="$emit('retry')" />
  </div>
  <div
    v-else-if="event === undefined"
    class="space-y-3 p-3"
    aria-busy="true"
    data-testid="ledger-detail-loading"
  >
    <span class="sr-only">Loading…</span>
    <Skeleton class="h-6 w-2/3" />
    <Skeleton class="h-4 w-1/2" />
    <Skeleton v-for="n in 6" :key="n" class="h-10 w-full" />
    <Skeleton class="h-40 w-full" />
  </div>
  <div
    v-else-if="event === null"
    class="p-3"
    data-testid="ledger-detail-unreadable"
  >
    <Alert status="warning">
      <AlertTitle>This event cannot be read</AlertTitle>
      <AlertDescription class="space-y-3">
        <p>{{ reason }}</p>
        <Button
          variant="outline"
          size="sm"
          data-testid="ledger-detail-head"
          @click="$emit('goHead')"
          >Go to head</Button
        >
      </AlertDescription>
    </Alert>
  </div>
  <div v-else class="p-3 text-sm" data-testid="ledger-detail-body">
    <h2
      class="flex flex-wrap items-center gap-2.5 text-lg font-semibold tracking-tight"
    >
      <LedgerKindGlyph :kind="event.kind" :erased="event.redacted" />
      {{ KIND_TITLE[event.kind] }}
      <Badge v-if="event.redacted" variant="outline" data-testid="ledger-erased"
        >Erased</Badge
      >
      <Badge v-if="isHead" variant="soft" data-testid="ledger-head-badge"
        >Head</Badge
      >
      <Badge
        v-if="brokenSeq === event.seq"
        variant="destructive"
        data-testid="ledger-verify-badge-break"
        >Chain breaks here</Badge
      >
    </h2>
    <p class="mt-0.5 text-muted-foreground" data-testid="ledger-subtitle">
      seq {{ event.seq }}, received {{ formatTimestampMs(event.receivedAt) }}
    </p>
    <div class="mt-2.5 flex flex-wrap gap-x-3.5 gap-y-1 text-xs">
      <RouterLink
        v-if="traceLink !== null"
        :to="traceLink"
        class="inline-flex items-center gap-1 text-primary hover:underline"
        data-testid="ledger-open-span"
        ><ExternalLink class="size-3.5" aria-hidden="true" />Open span in
        Traces</RouterLink
      >
      <button
        type="button"
        class="inline-flex items-center gap-1 text-primary hover:underline"
        data-testid="ledger-copy-link"
        @click="copyText(link)"
      >
        <LinkIcon class="size-3.5" aria-hidden="true" />Copy link to this event
      </button>
    </div>
    <dl class="mt-3.5">
      <div
        class="grid grid-cols-[7.5rem_minmax(0,1fr)] gap-3 border-t border-border py-2 [&>dd]:min-w-0 [&>dt]:text-muted-foreground"
      >
        <dt>Seq</dt>
        <dd class="tabular-nums" data-testid="ledger-fact-seq">
          {{ event.seq }}
        </dd>
      </div>
      <div
        class="grid grid-cols-[7.5rem_minmax(0,1fr)] gap-3 border-t border-border py-2 [&>dd]:min-w-0 [&>dt]:text-muted-foreground"
      >
        <dt>Kind</dt>
        <dd data-testid="ledger-fact-kind">{{ event.kind }}</dd>
      </div>
      <div
        class="grid grid-cols-[7.5rem_minmax(0,1fr)] gap-3 border-t border-border py-2 [&>dd]:min-w-0 [&>dt]:text-muted-foreground"
      >
        <dt>Hash</dt>
        <dd data-testid="ledger-fact-hash">
          <LedgerHash
            :value="event.hash"
            label="hash"
            copy-testid="ledger-copy-hash"
          />
        </dd>
      </div>
      <div
        class="grid grid-cols-[7.5rem_minmax(0,1fr)] gap-3 border-t border-border py-2 [&>dd]:min-w-0 [&>dt]:text-muted-foreground"
      >
        <dt>Previous hash</dt>
        <dd>
          <span data-testid="ledger-fact-prev-hash"
            ><LedgerHash
              :value="event.prevHash"
              label="previous hash"
              copy-testid="ledger-copy-prev-hash"
          /></span>
          <p
            v-if="event.prevHash === null"
            class="mt-0.5 text-xs text-muted-foreground"
            data-testid="ledger-first-event"
          >
            First event of the chain
          </p>
          <p
            v-else-if="prevIsFloor"
            class="mt-0.5 text-xs text-muted-foreground"
            data-testid="ledger-floor-note"
          >
            The hash of the stored floor (seq {{ floor?.seq }}). That event was
            removed by the retention.
          </p>
          <button
            v-else
            type="button"
            class="mt-0.5 text-xs text-primary hover:underline"
            data-testid="ledger-detail-prev"
            @click="$emit('openPrev')"
          >
            Open seq {{ prevSeq }}
          </button>
          <LedgerNeighbourState
            v-if="neighbour?.dir === 'prev'"
            :status="neighbour.status"
            which="older"
            @retry="$emit('openPrev')"
          />
        </dd>
      </div>
      <div
        class="grid grid-cols-[7.5rem_minmax(0,1fr)] gap-3 border-t border-border py-2 [&>dd]:min-w-0 [&>dt]:text-muted-foreground"
      >
        <dt>Next hash</dt>
        <dd>
          <span data-testid="ledger-fact-next-hash"
            ><LedgerHash
              :value="event.nextHash"
              label="next hash"
              copy-testid="ledger-copy-next-hash"
          /></span>
          <p
            v-if="isHead"
            class="mt-0.5 text-xs text-muted-foreground"
            data-testid="ledger-head-note"
          >
            None: this event is the head of the chain.
          </p>
          <button
            v-else
            type="button"
            class="mt-0.5 text-xs text-primary hover:underline"
            data-testid="ledger-detail-next"
            @click="$emit('openNext')"
          >
            Open seq {{ nextSeq }}
          </button>
          <LedgerNeighbourState
            v-if="neighbour?.dir === 'next'"
            :status="neighbour.status"
            which="newer"
            @retry="$emit('openNext')"
          />
        </dd>
      </div>
      <div
        class="grid grid-cols-[7.5rem_minmax(0,1fr)] gap-3 border-t border-border py-2 [&>dd]:min-w-0 [&>dt]:text-muted-foreground"
      >
        <dt>Content hash</dt>
        <dd data-testid="ledger-fact-content-hash">
          <LedgerHash
            :value="event.contentHash"
            label="content hash"
            copy-testid="ledger-copy-content-hash"
          />
        </dd>
      </div>
      <div
        class="grid grid-cols-[7.5rem_minmax(0,1fr)] gap-3 border-t border-border py-2 [&>dd]:min-w-0 [&>dt]:text-muted-foreground"
      >
        <dt>Received</dt>
        <dd class="tabular-nums" data-testid="ledger-fact-received">
          {{ formatTimestampMs(event.receivedAt) }}
        </dd>
      </div>
      <div
        class="grid grid-cols-[7.5rem_minmax(0,1fr)] gap-3 border-t border-border py-2 [&>dd]:min-w-0 [&>dt]:text-muted-foreground"
      >
        <dt>Event time</dt>
        <dd class="tabular-nums" data-testid="ledger-fact-event-time">
          {{
            event.eventTime === null ? "—" : formatTimestampMs(event.eventTime)
          }}
        </dd>
      </div>
      <template v-if="event.kind === 'span'">
        <div
          class="grid grid-cols-[7.5rem_minmax(0,1fr)] gap-3 border-t border-border py-2 [&>dd]:min-w-0 [&>dt]:text-muted-foreground"
        >
          <dt>Trace ID</dt>
          <dd data-testid="ledger-fact-trace-id">
            <span v-if="event.traceId === null" class="text-muted-foreground"
              >— (erased)</span
            >
            <span v-else class="flex items-start gap-1"
              ><code class="flex-1 font-mono text-xs break-all">{{
                event.traceId
              }}</code
              ><LedgerCopyButton
                :value="event.traceId"
                label="trace ID"
                testid="ledger-copy-trace-id"
            /></span>
          </dd>
        </div>
        <div
          class="grid grid-cols-[7.5rem_minmax(0,1fr)] gap-3 border-t border-border py-2 [&>dd]:min-w-0 [&>dt]:text-muted-foreground"
        >
          <dt>Span ID</dt>
          <dd data-testid="ledger-fact-span-id">
            <span v-if="event.spanId === null" class="text-muted-foreground"
              >— (erased)</span
            >
            <span v-else class="flex items-start gap-1"
              ><code class="flex-1 font-mono text-xs break-all">{{
                event.spanId
              }}</code
              ><LedgerCopyButton
                :value="event.spanId"
                label="span ID"
                testid="ledger-copy-span-id"
            /></span>
          </dd>
        </div>
        <div
          class="grid grid-cols-[7.5rem_minmax(0,1fr)] gap-3 border-t border-border py-2 [&>dd]:min-w-0 [&>dt]:text-muted-foreground"
        >
          <dt>Resource hash</dt>
          <dd data-testid="ledger-fact-resource-hash">
            <LedgerHash
              :value="event.resourceHash"
              label="resource hash"
              copy-testid="ledger-copy-resource-hash"
            />
          </dd>
        </div>
        <div
          class="grid grid-cols-[7.5rem_minmax(0,1fr)] gap-3 border-t border-border py-2 [&>dd]:min-w-0 [&>dt]:text-muted-foreground"
        >
          <dt>Scope hash</dt>
          <dd data-testid="ledger-fact-scope-hash">
            <LedgerHash
              :value="event.scopeHash"
              label="scope hash"
              copy-testid="ledger-copy-scope-hash"
            />
          </dd>
        </div>
      </template>
    </dl>
    <div class="mt-4 flex items-center justify-between text-sm font-semibold">
      Payload
      <LedgerCopyButton
        v-if="!event.redacted"
        :value="compact"
        label="payload"
        testid="ledger-copy-payload"
      />
    </div>
    <div
      v-if="event.redacted"
      class="mt-2 rounded-lg border-[1.5px] border-dashed border-border p-3.5 text-muted-foreground"
      data-testid="ledger-payload-erased"
    >
      <b class="mb-0.5 block font-semibold text-foreground"
        >The payload was erased</b
      >
      An end-user erasure removed it. The event keeps its hash, so the chain
      stays whole and can still be verified.
    </div>
    <pre
      v-else
      class="mt-2 max-h-[360px] overflow-auto rounded-lg border border-border bg-muted p-3 font-mono text-xs leading-relaxed whitespace-pre"
      tabindex="0"
      aria-label="Payload"
      data-testid="ledger-payload"
    ><template v-for="(t, i) in tokens" :key="i"><span :class="TOKEN_CLASS[t.kind]">{{ t.text }}</span></template></pre>
  </div>
</template>
