<script setup lang="ts">
/**
 * The keys of one environment as rows, one state per key in the fixed palette: in use (green,
 * last used), never used (grey), rejected and still sent (red, the fix behind the (i)), replaced
 * by a rotation and not revoked yet (amber, with Revoke), revoked (grey, last). Active keys carry
 * Rotate. Without a client clock (before the page is mounted) a rejection is judged without its age limit.
 */
import { useClientNow } from "@/composables/useClientNow";
import { computed } from "vue";
import { RotateCw } from "@lucide/vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import { Button } from "@/components/ui/button";
import { pendingRejection } from "#shared/api-keys";
import { REJECTION_HELP, REJECTION_LABEL, formatAgo } from "@/lib/api-keys";
import { formatDateTime, formatDay } from "@/lib/format";
import { TONE_TEXT, type StateTone } from "@/lib/state-tone";
import type { EnvkeysKeyBody as ApiKeySummary } from "@/generated/api/types.gen";

const props = defineProps<{
  keys: ApiKeySummary[];
  canRotate: boolean;
  canRevoke: boolean;
  /** Text of the empty list; it names the environment where the list sits under a selector. */
  emptyText?: string;
}>();
defineEmits<{ rotate: [key: ApiKeySummary]; revoke: [key: ApiKeySummary] }>();

const now = useClientNow();

interface KeyState {
  text: string;
  tone: StateTone;
  dot: string;
  help: string | null;
}

/** "2 min ago" once the client clock runs; the absolute time before. */
function ago(iso: string): string {
  return now.value === null ? formatDateTime(iso) : formatAgo(iso, now.value);
}

function stateOf(key: ApiKeySummary): KeyState {
  const rejection = pendingRejection(key, now.value ?? undefined);
  if (rejection !== null)
    return {
      text: `rejected ${ago(rejection.at)} · ${REJECTION_LABEL[rejection.reason]}`,
      tone: "failed",
      dot: "bg-destructive",
      help: REJECTION_HELP[rejection.reason],
    };
  if (key.revokedAt !== null)
    return {
      text: `revoked ${formatDay(key.revokedAt)}`,
      tone: "neutral",
      dot: "bg-muted-foreground/40",
      help: null,
    };
  if (key.replacedById !== null)
    return {
      text: "replaced, still in use",
      tone: "attention",
      dot: "border-2 border-warning",
      help: "Rotated: revoke it once the collector sends the new key.",
    };
  if (key.lastUsedAt === null)
    return {
      text: "never used",
      tone: "neutral",
      dot: "border-2 border-muted-foreground/60",
      help: null,
    };
  return { text: "in use", tone: "ok", dot: "bg-success", help: null };
}

/** Quiet revoked keys last, newest first inside each half. */
const rows = computed(() => {
  const quiet = (key: ApiKeySummary): number =>
    Number(
      key.revokedAt !== null &&
        pendingRejection(key, now.value ?? undefined) === null,
    );
  return [...props.keys]
    .sort(
      (a, b) => quiet(a) - quiet(b) || b.createdAt.localeCompare(a.createdAt),
    )
    .map((key) => ({ key, state: stateOf(key) }));
});
</script>

<template>
  <ul class="@container divide-y divide-border" data-testid="key-rows">
    <li
      v-if="rows.length === 0"
      class="px-3.5 py-3 text-sm text-muted-foreground"
      data-testid="key-rows-none"
    >
      {{ emptyText ?? "No keys yet." }}
    </li>
    <li
      v-for="{ key, state } in rows"
      :key="key.id"
      class="grid grid-cols-[0.75rem_minmax(0,1fr)_auto] items-center gap-x-3 gap-y-0.5 px-3.5 py-2 @2xl:grid-cols-[0.75rem_minmax(0,1.2fr)_8rem_minmax(0,1.6fr)_6.5rem]"
      :data-testid="`key-row-${key.id}`"
      :data-tone="state.tone"
    >
      <span :class="['size-2 rounded-full', state.dot]" aria-hidden="true" />
      <span
        :class="[
          'truncate text-sm font-medium',
          key.revokedAt !== null &&
            state.tone === 'neutral' &&
            'text-muted-foreground',
        ]"
        :data-testid="`key-name-${key.id}`"
        >{{ key.name }}</span
      >
      <code
        class="col-start-2 row-start-2 truncate font-mono text-xs text-muted-foreground @2xl:col-start-auto @2xl:row-start-auto"
        >{{ key.prefix }}…</code
      >
      <span
        :class="[
          'col-start-2 row-start-3 inline-flex items-center gap-1 text-sm tabular-nums @2xl:col-start-auto @2xl:row-start-auto',
          TONE_TEXT[state.tone],
        ]"
        :data-testid="`key-state-${key.id}`"
      >
        {{ state.text
        }}<span
          v-if="state.tone === 'ok' && key.lastUsedAt"
          class="text-muted-foreground"
          >· {{ ago(key.lastUsedAt) }}</span
        >
        <InfoPopover
          v-if="state.help"
          :label="`${key.name} state`"
          :text="state.help"
          :testid="`key-help-${key.id}`"
        />
      </span>
      <span
        class="col-start-3 row-span-3 row-start-1 flex justify-end @2xl:col-start-auto @2xl:row-span-1 @2xl:row-start-auto"
      >
        <Button
          v-if="
            key.revokedAt === null && key.replacedById === null && canRotate
          "
          variant="outline"
          size="sm"
          :data-testid="`key-rotate-${key.id}`"
          @click="$emit('rotate', key)"
          ><RotateCw />Rotate</Button
        >
        <Button
          v-else-if="
            key.revokedAt === null && key.replacedById !== null && canRevoke
          "
          variant="outline"
          size="sm"
          class="border-destructive/50 text-destructive"
          :data-testid="`key-revoke-${key.id}`"
          @click="$emit('revoke', key)"
          >Revoke</Button
        >
      </span>
    </li>
  </ul>
</template>
