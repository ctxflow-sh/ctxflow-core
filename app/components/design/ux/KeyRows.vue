<script setup lang="ts">
/**
 * M9: the keys of one environment as rows, one state per key in the fixed palette: in use (green,
 * last used), never used (grey), rejected and still sent (red, the fix behind the (i)), replaced
 * by a rotation and not revoked yet (amber, with Revoke), revoked (grey, last). Active keys carry
 * Rotate.
 */
import { RotateCw } from "@lucide/vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import { Button } from "@/components/ui/button";
import { TONE_TEXT, type StateTone } from "@/design/ux-p1";
import { MOCK_NOW, type ApiKeyRow } from "@/design/ux-p3";
import {
  REJECTION_HELP,
  REJECTION_LABEL,
  formatAgo,
  pendingRejection,
} from "@/lib/api-keys";
import { formatDay } from "@/lib/format";

const props = defineProps<{ keys: ApiKeyRow[] }>();
defineEmits<{ rotate: [key: ApiKeyRow] }>();

interface KeyState {
  text: string;
  tone: StateTone;
  dot: string;
  help: string | null;
}

function stateOf(k: ApiKeyRow): KeyState {
  const r = pendingRejection(k, MOCK_NOW);
  if (r !== null)
    return {
      text: `rejected ${formatAgo(r.at, MOCK_NOW)} · ${REJECTION_LABEL[r.reason]}`,
      tone: "failed",
      dot: "bg-destructive",
      help: REJECTION_HELP[r.reason],
    };
  if (k.revokedAt !== null)
    return {
      text: `revoked ${formatDay(k.revokedAt)}`,
      tone: "neutral",
      dot: "bg-muted-foreground/40",
      help: null,
    };
  if (k.replacedById !== null)
    return {
      text: "replaced, still in use",
      tone: "attention",
      dot: "border-2 border-warning",
      help: "Rotated: revoke it once the collector sends the new key.",
    };
  if (k.lastUsedAt === null)
    return {
      text: "never used",
      tone: "neutral",
      dot: "border-2 border-muted-foreground/60",
      help: null,
    };
  return { text: "in use", tone: "ok", dot: "bg-success", help: null };
}

/** Revoked keys last, newest first inside each half. */
const rows = computed(() =>
  [...props.keys]
    .sort(
      (a, b) =>
        Number(a.revokedAt !== null && pendingRejection(a, MOCK_NOW) === null) -
          Number(
            b.revokedAt !== null && pendingRejection(b, MOCK_NOW) === null,
          ) || b.createdAt.localeCompare(a.createdAt),
    )
    .map((k) => ({ k, s: stateOf(k) })),
);
</script>

<template>
  <ul
    class="divide-y divide-border rounded-lg border border-border bg-card"
    data-testid="key-rows"
  >
    <li
      v-for="{ k, s } in rows"
      :key="k.id + k.name"
      class="grid grid-cols-[0.75rem_minmax(0,1fr)_auto] items-center gap-x-3 gap-y-0.5 px-4 py-3 sm:grid-cols-[0.75rem_minmax(0,1.2fr)_8rem_minmax(0,1.6fr)_6.5rem] sm:px-5"
      :data-testid="`key-row-${k.name}`"
      :data-tone="s.tone"
    >
      <span :class="['size-2 rounded-full', s.dot]" aria-hidden="true" />
      <span
        :class="[
          'truncate text-sm font-medium',
          k.revokedAt !== null &&
            s.tone === 'neutral' &&
            'text-muted-foreground',
        ]"
        >{{ k.name }}</span
      >
      <code
        class="col-start-2 row-start-2 truncate font-mono text-xs text-muted-foreground sm:col-start-auto sm:row-start-auto"
        >{{ k.prefix }}…</code
      >
      <span
        :class="[
          'col-start-2 row-start-3 inline-flex items-center gap-1 text-sm tabular-nums sm:col-start-auto sm:row-start-auto',
          TONE_TEXT[s.tone],
        ]"
      >
        {{ s.text
        }}<span
          v-if="s.tone === 'ok' && k.lastUsedAt"
          class="text-muted-foreground"
          >· {{ formatAgo(k.lastUsedAt, MOCK_NOW) }}</span
        >
        <InfoPopover
          v-if="s.help"
          :label="`${k.name} state`"
          :text="s.help"
          :testid="`key-help-${k.name}`"
        />
      </span>
      <span
        class="col-start-3 row-span-3 row-start-1 flex justify-end sm:col-start-auto sm:row-span-1 sm:row-start-auto"
      >
        <Button
          v-if="k.revokedAt === null && k.replacedById === null"
          variant="outline"
          size="sm"
          :data-testid="`key-rotate-${k.name}`"
          @click="$emit('rotate', k)"
          ><RotateCw />Rotate</Button
        >
        <Button
          v-else-if="k.replacedById !== null"
          variant="outline"
          size="sm"
          class="border-destructive/50 text-destructive"
          :data-testid="`key-revoke-${k.name}`"
          >Revoke</Button
        >
      </span>
    </li>
  </ul>
</template>
