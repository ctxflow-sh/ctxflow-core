<script setup lang="ts">
/**
 * Tool calls of a turn in the chunk-row language: `name · duration`, a failed call
 * marked `Failed` in red; a call that went well carries no mark. Where it ran, the error message and the span ids live in the expandable detail.
 */

import { RouterLink } from "vue-router";
import { ref, watch, nextTick, useId } from "vue";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { ChevronRight, Wrench } from "@lucide/vue";
import CopyId from "@/components/app/CopyId.vue";
import CallActivityLines from "@/components/views/CallActivityLines.vue";
import TextBlock from "@/components/views/TextBlock.vue";
import { Badge } from "@/components/ui/badge";
import { formatMs } from "@/lib/format";
import LedgerSeqLink from "@/components/ledger/LedgerSeqLink.vue";
import { spanTo } from "@/lib/trace-links";
import { NOT_RECEIVED, type CallTexts, type TextsOf } from "@/lib/turn-text";
import {
  declaredText,
  hasActivity,
  toolLabel,
  type CallRow,
} from "@/lib/turn-view";
import type { AnalyticsTextValue as TextValue } from "@/generated/api/types.gen";

const props = defineProps<{
  rows: CallRow[];
  defaultOpen?: string | null;
  /** Input, result and error text of each call by row id; absent where text is not shown. */
  texts?: TextsOf<Map<string, CallTexts>>;
}>();

/** One text of a call: undefined while loading, null when the texts failed to load. */
function textOf(
  c: CallRow,
  part: "input" | "output" | "error",
): TextValue | null | undefined {
  const values = props.texts?.values;
  if (values === undefined || values === null) return values;
  return values.get(c.id)?.[part] ?? NOT_RECEIVED;
}

const pathOf = useEnvPathOf();
const open = ref(new Set<string>());
const uid = useId();
const detailId = (id: string): string => `call-detail-${uid}-${id}`;

/** Opens the row of a call by its hashed `spanRef` (`?call=`); either span of a client and server pair matches. */
watch(
  () => props.defaultOpen,
  async (id) => {
    const row =
      id === null || id === undefined
        ? undefined
        : props.rows.find((r) => r.spans.some((s) => s.spanRef === id));
    if (row === undefined) return;
    open.value = new Set(open.value).add(row.id);

    await nextTick();
    document
      .getElementById(detailId(row.id))
      ?.scrollIntoView({ block: "nearest" });
  },
  { immediate: true },
);
function toggle(id: string): void {
  const next = new Set(open.value);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  open.value = next;
}
</script>

<template>
  <ol
    class="divide-y divide-border border-y border-border"
    data-testid="call-rows"
  >
    <li
      v-for="c in rows"
      :key="c.id"
      data-testid="call-row"
      :data-status="c.status"
    >
      <button
        type="button"
        class="grid w-full grid-cols-[1.25rem_minmax(0,1fr)_auto_3.5rem_1rem] items-center gap-x-3 px-3 py-2.5 text-left outline-none hover:bg-accent/30 focus-visible:bg-accent/40 sm:px-4"
        :aria-expanded="open.has(c.id)"
        :aria-controls="detailId(c.id)"
        data-testid="call-toggle"
        @click="toggle(c.id)"
      >
        <Wrench
          :class="[
            'size-3.5',
            c.status === 'failed'
              ? 'text-destructive'
              : 'text-muted-foreground',
          ]"
          aria-hidden="true"
        />
        <span class="min-w-0 truncate"
          ><span data-testid="call-name">{{ toolLabel(c.name) }}</span
          ><span
            v-if="c.serverName !== null"
            class="text-muted-foreground"
            data-testid="call-server"
          >
            · {{ c.serverName }}</span
          ></span
        >
        <span class="flex items-center gap-2">
          <Badge
            v-if="c.access === 'write'"
            variant="outline"
            data-testid="call-access"
            data-access="write"
            >write</Badge
          >
          <span
            class="text-sm font-medium text-destructive"
            data-testid="call-status"
            >{{ c.status === "failed" ? "Failed" : "" }}</span
          >
        </span>
        <span
          class="text-right text-sm text-muted-foreground tabular-nums"
          data-testid="call-duration"
          >{{ c.durationMs === null ? "" : formatMs(c.durationMs) }}</span
        >
        <ChevronRight
          :class="[
            'size-4 text-muted-foreground transition-transform',
            open.has(c.id) ? 'rotate-90' : '',
          ]"
          aria-hidden="true"
        />
      </button>
      <div
        v-if="
          c.declaredOperation !== null ||
          hasActivity(c.activity) ||
          c.activity.transport.length > 0
        "
        class="flex flex-col gap-1 border-t border-dashed border-border px-3 py-2 sm:pr-4 sm:pl-12"
        data-testid="call-calls"
      >
        <p
          v-if="c.declaredOperation !== null"
          class="text-xs text-muted-foreground"
          data-testid="call-declared"
          :data-mismatch="c.declaredMismatch"
        >
          {{ declaredText(c.declaredOperation, c.access, c.declaredMismatch) }}
        </p>
        <CallActivityLines :activity="c.activity" />
      </div>
      <div
        v-if="open.has(c.id)"
        :id="detailId(c.id)"
        class="flex flex-col gap-2 border-t border-dashed border-border bg-muted/30 px-3 py-3 text-sm sm:pr-4 sm:pl-12"
        data-testid="call-detail"
      >
        <p
          v-if="c.status === 'failed'"
          class="text-destructive"
          data-testid="call-message"
        >
          The call ended with an error.
        </p>
        <template v-if="texts">
          <TextBlock
            v-if="c.status === 'failed'"
            label="Error"
            :value="textOf(c, 'error')"
            :store-text="texts.settings.storeText"
            :retention-days="texts.settings.retentionDays"
            testid="call-error-text"
          />
          <TextBlock
            label="Input"
            :value="textOf(c, 'input')"
            :store-text="texts.settings.storeText"
            :retention-days="texts.settings.retentionDays"
            testid="call-input-text"
          />
          <TextBlock
            label="Result"
            :value="textOf(c, 'output')"
            :store-text="texts.settings.storeText"
            :retention-days="texts.settings.retentionDays"
            testid="call-output-text"
          />
        </template>
        <p class="text-muted-foreground">
          {{
            c.remote
              ? "Remote call: client and server side."
              : "Ran inside the agent."
          }}
        </p>
        <dl
          class="flex flex-wrap gap-x-5 gap-y-1 text-xs text-muted-foreground"
        >
          <div
            v-for="s in c.spans"
            :key="s.id"
            class="flex items-center gap-1.5"
          >
            <dt class="capitalize">{{ s.side }}</dt>
            <dd>
              <CopyId
                :value="String(s.id)"
                :label="`${s.side} call id`"
                :testid="`call-id-${s.id}`"
              />
            </dd>
          </div>
        </dl>
        <p class="flex flex-wrap gap-x-4 gap-y-1 text-xs">
          <RouterLink
            v-for="s in c.spans"
            :key="s.id"
            :to="spanTo(pathOf, s.span)"
            class="text-primary underline-offset-2 hover:underline"
            data-testid="call-span-link"
            >View span<template v-if="c.spans.length > 1">
              ({{ s.side }})</template
            ></RouterLink
          >
          <LedgerSeqLink
            v-for="s in c.spans"
            :key="`ledger-${s.id}`"
            :seq="s.span.ledgerSeq"
            :label="
              c.spans.length > 1
                ? `View in ledger (${s.side})`
                : 'View in ledger'
            "
            testid="call-ledger-link"
          />
        </p>
      </div>
    </li>
  </ol>
</template>
