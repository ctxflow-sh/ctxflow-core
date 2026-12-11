<script setup lang="ts">
/**
 * One stored text of a turn (ADR-014): a label and the text, scrollable. A missing text is one
 * plain line that says why (expired, over the size cap, not sent, Store text off), never an empty
 * box. `value` undefined means the texts are still loading; null means they could not be loaded.
 */
import type { TextValue } from "#shared/turn-text";
import { plainCodes } from "@/lib/signals";
import { formatBytes, utf8Bytes } from "@/lib/format";

const props = defineProps<{
  label: string;
  value: TextValue | null | undefined;
  /** «Store text» of the project now. */
  storeText: boolean;
  retentionDays: number;
  testid: string;
}>();

/** Why there is no text, in one line; null when there is text. */
const reason = computed((): string | null => {
  const v = props.value;
  if (v === undefined) return "Loading text…";
  if (v === null) return "Text could not be loaded.";
  switch (v.state) {
    case "stored":
    case "truncated":
      return null;
    case "expired":
      return `Text expired: the project keeps text ${props.retentionDays} days.`;
    case "over_cap":
      return `Not stored: this step sent more text than the size cap (${formatBytes(v.bytes ?? 0)} here).`;
    case "not_shown":
      return "Not shown: this turn has more text than one page holds.";
    case "not_received":
      return props.storeText
        ? "No text received: the instrumentation may not record it."
        : "Not stored: Store text is off for this project.";
  }
  return null;
});
</script>

<template>
  <div
    class="flex flex-col gap-1"
    :data-testid="testid"
    :data-state="value === undefined ? 'loading' : (value?.state ?? 'error')"
  >
    <span class="text-xs text-muted-foreground">{{ label }}</span>
    <p v-if="reason !== null" class="text-muted-foreground italic">
      {{ plainCodes(reason) }}
    </p>
    <template v-else-if="value">
      <pre
        class="max-h-60 overflow-auto rounded-md border border-border bg-background px-3 py-2 font-mono text-xs break-words whitespace-pre-wrap text-foreground"
        data-testid="text-value"
        >{{ value.text }}</pre>
      <span
        v-if="value.state === 'truncated'"
        class="text-xs text-muted-foreground tabular-nums"
        data-testid="text-truncated"
        >First {{ formatBytes(utf8Bytes(value.text ?? "")) }} of
        {{ formatBytes(value.bytes ?? 0) }} kept.</span
      >
    </template>
  </div>
</template>
