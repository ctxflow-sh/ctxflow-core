<script setup lang="ts">
/** One model connection: what it is, the state of its key, and the test with its result under the row. */
import { Loader2Icon } from "@lucide/vue";
import { useMutation } from "@tanstack/vue-query";
import { computed, watch } from "vue";
import { Button } from "@/components/ui/button";
import { testLlmConnectionMutation } from "@/generated/api/@tanstack/vue-query.gen";
import type { LlmconnectionsConnectionBody as Connection } from "@/generated/api/types.gen";
import { formatAgo } from "@/lib/api-keys";
import { errorMessage } from "@/lib/errors";
import { formatDay } from "@/lib/format";
import {
  MODEL_PROVIDER_LABELS,
  modelTestMessage,
} from "@/lib/model-connections";

const props = defineProps<{
  projectId: string;
  connection: Connection;
  canConfigure: boolean;
  /** Changes when the key is replaced, also when the shown characters stay the same. */
  keyRevision: number;
  /** The client clock; null before it is read. */
  now: number | null;
}>();
defineEmits<{ "replace-key": []; delete: [] }>();

const test = useMutation(testLlmConnectionMutation());
function runTest(): void {
  test.mutate({
    path: { projectId: props.projectId, connectionId: props.connection.id },
  });
}
// A result is about the key that was tested.
watch(
  () => [
    props.keyRevision,
    props.connection.keyState,
    props.connection.keyLast4,
  ],
  () => test.reset(),
);

const keyText = computed(() => {
  const { keyState, keyLast4 } = props.connection;
  if (keyState === "needs_new_key") return "Needs a new key";
  if (keyState === "none") return "No key";
  return keyLast4 === "" ? "Key saved" : `Key ends in ${keyLast4}`;
});

const lastUsed = computed(() => {
  const at = props.connection.lastUsedAt;
  if (at === null) return "never used";
  return `used ${props.now === null ? formatDay(at) : formatAgo(at, props.now)}`;
});

const result = computed(() => {
  if (test.error.value)
    return {
      ok: false,
      text: errorMessage(test.error.value, "Could not test the connection."),
    };
  const data = test.data.value;
  if (data === undefined) return null;
  return { ok: data.ok, text: modelTestMessage(data.failure) };
});
</script>

<template>
  <li
    class="flex flex-col gap-1.5 px-3.5 py-2.5"
    data-testid="llm-connection-row"
  >
    <div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
      <div class="min-w-0">
        <p class="truncate text-sm font-medium">{{ connection.name }}</p>
        <p class="text-[13px] break-words text-muted-foreground">
          {{ MODEL_PROVIDER_LABELS[connection.provider] }} ·
          <span
            :class="
              connection.keyState === 'needs_new_key' && 'text-destructive'
            "
            data-testid="llm-connection-key-state"
            >{{ keyText }}</span
          >
          · {{ lastUsed }}
        </p>
        <p
          v-if="connection.baseUrl"
          class="font-mono text-xs break-all text-muted-foreground"
        >
          {{ connection.baseUrl }}
        </p>
      </div>
      <div v-if="canConfigure" class="flex flex-wrap items-center gap-2">
        <Button
          variant="outline"
          size="sm"
          :disabled="test.isPending.value"
          :aria-label="`Test ${connection.name}`"
          data-testid="llm-connection-test"
          @click="runTest"
        >
          <Loader2Icon v-if="test.isPending.value" class="animate-spin" />
          Test
        </Button>
        <Button
          variant="outline"
          size="sm"
          :aria-label="`Replace the key of ${connection.name}`"
          data-testid="llm-connection-replace-key"
          @click="$emit('replace-key')"
          >Replace key</Button
        >
        <Button
          variant="outline"
          size="sm"
          class="border-destructive/50 text-destructive"
          :aria-label="`Delete ${connection.name}`"
          data-testid="llm-connection-delete"
          @click="$emit('delete')"
          >Delete</Button
        >
      </div>
    </div>
    <p
      role="status"
      :class="[
        'text-[13px]',
        result?.ok ? 'text-success' : 'text-destructive',
        result === null && 'sr-only',
      ]"
      data-testid="llm-connection-test-result"
    >
      {{ result?.text }}
    </p>
  </li>
</template>
