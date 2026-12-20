<script setup lang="ts">
/**
 * Finds an event by its whole hash. Enter looks it up (trimmed, lower-cased); a malformed hash makes
 * no request. The messages show in a popover under the field (`role="status"`).
 */
import { Search } from "@lucide/vue";
import { computed, nextTick, ref, watch } from "vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { normalizeHash } from "@/lib/ledger";

const props = defineProps<{
  /** Looks the hash up and opens the event; says whether it exists. Rejects when the read fails. */
  find: (hash: string) => Promise<"found" | "notfound">;
}>();

type State = "idle" | "loading" | "invalid" | "notfound" | "error";
const MESSAGES: Record<"loading" | "invalid" | "notfound", string> = {
  loading: "Looking up the hash…",
  invalid: "Enter a full hash: 64 hexadecimal characters.",
  notfound:
    "No kept event has this hash. It may be older than the retention, or not in this environment.",
};

const value = ref("");
const state = ref<State>("idle");
const field = ref<{ $el: HTMLInputElement } | null>(null);
// Typing again takes the old message away.
watch(value, () => {
  if (state.value !== "loading") state.value = "idle";
});
const failed = computed(
  () => state.value !== "idle" && state.value !== "loading",
);

/** Puts the focus back in the field with the caret at the end. */
async function refocus(): Promise<void> {
  await nextTick();
  const input = field.value?.$el;
  if (input === undefined) return;
  input.focus();
  input.setSelectionRange(input.value.length, input.value.length);
}

async function submit(): Promise<void> {
  if (state.value === "loading") return;
  const hash = normalizeHash(value.value);
  if (hash === null) {
    state.value = "invalid";
    await refocus();
    return;
  }
  state.value = "loading";
  try {
    const outcome = await props.find(hash);
    if (outcome === "found") {
      value.value = "";
      state.value = "idle";
    } else {
      state.value = "notfound";
      await refocus();
    }
  } catch {
    state.value = "error";
    await refocus();
  }
}
function clear(): void {
  value.value = "";
  state.value = "idle";
}
</script>

<template>
  <div class="relative w-[330px] max-md:w-full max-md:flex-1">
    <Search
      class="pointer-events-none absolute top-2 left-2.5 size-4 text-muted-foreground"
      aria-hidden="true"
    />
    <Input
      ref="field"
      v-model="value"
      size="sm"
      class="pl-8 font-mono"
      type="text"
      autocomplete="off"
      spellcheck="false"
      placeholder="Find by hash (64 hex characters)"
      aria-label="Find an event by its hash"
      :aria-invalid="failed ? 'true' : undefined"
      data-testid="ledger-hash-search"
      @keydown.enter.prevent="submit"
      @keydown.esc.prevent.stop="clear"
    />
    <Alert
      v-if="state === 'error'"
      variant="destructive"
      class="absolute top-10 right-0 left-0 z-20 w-auto text-xs shadow-lg"
      data-state="error"
      data-testid="ledger-search-message"
    >
      <AlertTitle>The lookup failed</AlertTitle>
      <AlertDescription class="space-y-2">
        <p>The server did not answer the search.</p>
        <Button
          variant="outline"
          size="sm"
          data-testid="ledger-search-retry"
          @click="submit"
          >Retry</Button
        >
      </AlertDescription>
    </Alert>
    <p
      v-else-if="state !== 'idle'"
      role="status"
      :class="[
        'absolute top-10 right-0 left-0 z-20 rounded-md border border-border bg-popover px-2.5 py-2 text-xs shadow-lg',
        failed && 'text-destructive',
      ]"
      :data-state="state"
      data-testid="ledger-search-message"
    >
      {{ MESSAGES[state] }}
    </p>
  </div>
</template>
