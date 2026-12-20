<script setup lang="ts">
/**
 * The events of a ledger page, newest first, with the chain gutter that joins each event to the one
 * below it (its previous event). A run of events that a hidden trace keeps out shows as one row.
 * Every row is a button for the keyboard (Enter or Space opens it).
 */
import { formatClockMs, formatDay } from "#shared/format-time";
import LedgerKindGlyph from "@/components/ledger/LedgerKindGlyph.vue";
import { Skeleton } from "@/components/ui/skeleton";
import { shortHash } from "@/lib/format";
import type { LedgerTableRow } from "@/lib/ledger";

defineProps<{
  rows: LedgerTableRow[];
  /** The `seq` open in the detail. */
  open: number | null;
  /** Placeholder rows to show instead of the events while a page is on its way (0: the events). */
  placeholder: number;
  /** The event where the last verification found the chain broken: its dot is red and its link dashed. */
  brokenSeq?: number | null;
}>();
const emit = defineEmits<{ open: [seq: number] }>();

function activate(event: KeyboardEvent, seq: number): void {
  event.preventDefault();
  emit("open", seq);
}
/** `3 hidden events (#12–#14)`. */
function gapText(from: number, to: number): string {
  return from === to
    ? `1 hidden event (#${from})`
    : `${to - from + 1} hidden events (#${from}–#${to})`;
}
const GUTTER =
  "relative w-[34px] p-0 before:absolute before:inset-y-0 before:left-4 before:border-l-[1.5px] before:border-primary/55";
</script>

<template>
  <table
    class="w-full border-collapse text-sm"
    aria-label="Ledger events"
    data-testid="ledger-table"
  >
    <thead>
      <tr class="text-left text-xs font-medium text-muted-foreground">
        <th class="w-[34px] border-b border-border p-0">
          <span class="sr-only">Chain</span>
        </th>
        <th class="border-b border-border px-2.5 py-2 font-medium">Seq</th>
        <th class="border-b border-border px-2.5 py-2 font-medium">Kind</th>
        <th class="border-b border-border px-2.5 py-2 font-medium">
          Hash ← previous hash
        </th>
        <th
          class="border-b border-border px-2.5 py-2 font-medium max-md:hidden"
        >
          Received
        </th>
      </tr>
    </thead>
    <tbody
      v-if="placeholder > 0"
      data-testid="ledger-table-loading"
      aria-busy="true"
    >
      <tr v-for="n in placeholder" :key="n" class="h-[38px]">
        <td :class="[GUTTER, 'border-b border-border']">
          <span
            class="absolute top-1/2 left-3 -mt-[5px] size-2.5 rounded-full border-[1.5px] border-primary bg-card"
          />
        </td>
        <td class="border-b border-border px-2.5">
          <Skeleton class="h-4 w-10" />
        </td>
        <td class="border-b border-border px-2.5">
          <Skeleton class="h-4 w-16" />
        </td>
        <td class="border-b border-border px-2.5">
          <Skeleton class="h-4 w-44" />
        </td>
        <td class="border-b border-border px-2.5 max-md:hidden">
          <Skeleton class="h-4 w-32" />
        </td>
      </tr>
    </tbody>
    <tbody v-else>
      <template
        v-for="(row, i) in rows"
        :key="row.type === 'gap' ? `gap-${row.from}` : row.event.seq"
      >
        <tr v-if="row.type === 'gap'" class="h-[30px]" data-testid="ledger-gap">
          <td
            :class="[
              GUTTER,
              'border-b border-border before:border-dashed',
              i === 0 && 'before:top-1/2',
              i === rows.length - 1 && 'before:bottom-1/2',
            ]"
          />
          <td
            colspan="4"
            class="border-b border-border px-2.5 text-xs text-muted-foreground"
          >
            {{ gapText(row.from, row.to) }}
          </td>
        </tr>
        <tr
          v-else
          class="h-[38px] cursor-pointer outline-none hover:bg-accent focus-visible:bg-accent focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:ring-inset aria-[current=true]:bg-accent"
          tabindex="0"
          :aria-current="open === row.event.seq ? 'true' : undefined"
          data-testid="ledger-row"
          :data-seq="row.event.seq"
          :data-kind="row.event.kind"
          :data-redacted="row.event.redacted ? 'true' : 'false'"
          @click="emit('open', row.event.seq)"
          @keydown.enter="activate($event, row.event.seq)"
          @keydown.space="activate($event, row.event.seq)"
        >
          <td
            :class="[
              GUTTER,
              brokenSeq === row.event.seq &&
                'before:border-dashed before:border-destructive!',
              'border-b border-border',
              i === 0 && 'before:top-1/2',
              i === rows.length - 1 && 'before:bottom-1/2',
            ]"
          >
            <span
              :class="[
                'absolute top-1/2 left-3 -mt-[5px] size-2.5 rounded-full border-[1.5px]',
                brokenSeq === row.event.seq
                  ? 'border-destructive bg-destructive'
                  : open === row.event.seq
                    ? 'border-primary bg-primary shadow-[0_0_24px_var(--primary)]'
                    : 'border-primary bg-card',
              ]"
              :data-broken="brokenSeq === row.event.seq ? 'true' : undefined"
              :data-open="open === row.event.seq ? 'true' : undefined"
              data-testid="ledger-dot"
            />
          </td>
          <td class="border-b border-border px-2.5 font-semibold tabular-nums">
            {{ row.event.seq }}
          </td>
          <td
            class="border-b border-border px-2.5 whitespace-nowrap text-muted-foreground"
          >
            <span class="inline-flex items-center gap-2">
              <LedgerKindGlyph
                :kind="row.event.kind"
                :erased="row.event.redacted"
              />
              {{ row.event.kind }}{{ row.event.redacted ? ", erased" : "" }}
            </span>
          </td>
          <td
            class="border-b border-border px-2.5 font-mono text-xs whitespace-nowrap"
          >
            {{ shortHash(row.event.hash)
            }}<span class="mx-1.5 font-sans text-muted-foreground">←</span
            ><span class="text-muted-foreground">{{
              shortHash(row.event.prevHash)
            }}</span>
          </td>
          <td
            class="border-b border-border px-2.5 whitespace-nowrap text-muted-foreground tabular-nums max-md:hidden"
          >
            {{ formatDay(row.event.receivedAt) }},
            {{ formatClockMs(row.event.receivedAt) }}
          </td>
        </tr>
      </template>
    </tbody>
  </table>
</template>
