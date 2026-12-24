<script setup lang="ts">
/**
 * The model of a judge run: a combobox over the models that the provider of the connection lists, asked when the field
 * shows and kept by the browser for some minutes. A name that is not listed can be written, because some servers do not list every model.
 */
import { useQuery } from "@tanstack/vue-query";
import { ChevronDown } from "@lucide/vue";
import {
  AutocompleteAnchor,
  AutocompleteContent,
  AutocompleteInput,
  AutocompleteItem,
  AutocompletePortal,
  AutocompleteRoot,
  AutocompleteTrigger,
  AutocompleteViewport,
} from "reka-ui";
import { computed, ref, useId } from "vue";
import { Button } from "@/components/ui/button";
import { inputClass } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { errorMessage, errorStatus } from "@/lib/errors";
import { formatCount } from "@/lib/judges";
import {
  CONNECTION_MODELS_KEY,
  modelTestMessage,
} from "@/lib/model-connections";
import { cn } from "@/lib/utils";
import { listLlmConnectionModels } from "@/generated/api/sdk.gen";

/** The most options drawn at once; typing narrows the rest. */
const SHOWN = 100;

/** How long a list that was read stays good: opening the dialog again does not call the provider. */
const FRESH_MS = 5 * 60_000;

const props = defineProps<{
  projectId: string;
  connectionId: string;
  /** The address and the end of the key: a change of either reads the list again. */
  baseUrl: string;
  keyLast4: string;
}>();
const model = defineModel<string>({ required: true });

const id = useId();
const noteId = `${id}-note`;

const list = useQuery(
  computed(() => {
    const path = {
      projectId: props.projectId,
      connectionId: props.connectionId,
    };
    return {
      queryKey: [CONNECTION_MODELS_KEY, path, props.baseUrl, props.keyLast4],
      queryFn: async ({ signal }: { signal: AbortSignal }) =>
        (await listLlmConnectionModels({ path, signal, throwOnError: true }))
          .data,
      // A failed read is not kept: the next opening tries again.
      staleTime: (query: { state: { data?: { failure: string | null } } }) =>
        query.state.data?.failure ? 0 : FRESH_MS,
      gcTime: FRESH_MS,
      retry: false,
      refetchOnWindowFocus: false,
      refetchOnReconnect: false,
    };
  }),
);
/** The daily limit of reads is used up: asking again does not help. */
const limited = computed(() => errorStatus(list.error.value) === 429);
const models = computed(() => list.data.value?.models ?? []);
const typed = computed(() => model.value.trim());
const listed = computed(() => models.value.some((m) => m.id === typed.value));
/** A listed name shows the whole list again, so that another one can be chosen. */
const matches = computed(() => {
  if (typed.value === "" || listed.value) return models.value;
  const words = typed.value.toLowerCase();
  return models.value.filter((m) =>
    `${m.id} ${m.name ?? ""}`.toLowerCase().includes(words),
  );
});
const shown = computed(() => matches.value.slice(0, SHOWN));

const open = ref(false);
/** A list not yet arrived has nothing to dismiss it, and would open after the person left. */
function leave(): void {
  if (models.value.length === 0) open.value = false;
}

const failed = computed(
  () => list.isError.value || Boolean(list.data.value?.failure),
);
/** What the person has to know about the list, below the field. */
const note = computed(() => {
  if (list.isFetching.value) return "Reading the models of this connection…";
  const failure = list.data.value?.failure;
  if (failure)
    return `${modelTestMessage(failure)} You can still write the name.`;
  if (list.isError.value) {
    const why = limited.value
      ? errorMessage(list.error.value, "Daily limit reached.")
      : "Could not read the models.";
    return `${why} You can still write the name.`;
  }
  if (models.value.length === 0)
    return "The provider lists no model. Write the name.";
  const count = `${formatCount(models.value.length)} ${models.value.length === 1 ? "model" : "models"}`;
  return list.data.value?.truncated
    ? `The list is cut at ${count}. Write the name if it is missing.`
    : `${count} listed. Another name can be written.`;
});

/** The button leaves while the list is read, so the focus goes to the field first. */
function readAgain(): void {
  document.getElementById(id)?.focus();
  void list.refetch();
}

const option =
  "cursor-default rounded-sm px-2 py-1.5 text-sm select-none [overflow-wrap:anywhere] data-[highlighted]:bg-accent data-[highlighted]:text-accent-foreground";
</script>

<template>
  <div class="min-w-0 space-y-1">
    <Label :for="id">Model</Label>
    <AutocompleteRoot
      v-model="model"
      v-model:open="open"
      ignore-filter
      open-on-click
    >
      <AutocompleteAnchor class="relative block">
        <AutocompleteInput
          :id="id"
          :class="cn(inputClass, 'pr-9 font-mono')"
          maxlength="200"
          spellcheck="false"
          autocapitalize="none"
          placeholder="Search or write a name"
          :aria-describedby="noteId"
          data-testid="judge-run-model"
          @keydown.enter.prevent
          @blur="leave"
        />
        <AutocompleteTrigger
          v-if="models.length > 0"
          class="absolute inset-y-0 right-0 flex w-9 items-center justify-center text-muted-foreground"
          aria-label="Show the models"
          data-testid="judge-run-model-toggle"
        >
          <ChevronDown class="size-4" aria-hidden="true" />
        </AutocompleteTrigger>
      </AutocompleteAnchor>
      <AutocompletePortal>
        <AutocompleteContent
          v-if="models.length > 0"
          position="popper"
          :side-offset="4"
          class="z-50 w-(--reka-combobox-trigger-width) overflow-hidden rounded-md border bg-popover text-popover-foreground shadow-md"
          data-testid="judge-run-model-list"
        >
          <AutocompleteViewport
            class="max-h-[min(16rem,var(--reka-combobox-content-available-height))] overflow-y-auto p-1"
          >
            <!-- First, so that Enter keeps what was written and never swaps it for a similar name. -->
            <AutocompleteItem
              v-if="typed !== '' && !listed"
              :value="typed"
              :class="option"
              data-testid="judge-run-model-written"
            >
              Use “<span class="font-mono">{{ typed }}</span
              >” as written
            </AutocompleteItem>
            <AutocompleteItem
              v-for="m in shown"
              :key="m.id"
              :value="m.id"
              :class="option"
              data-testid="judge-run-model-option"
              :data-model="m.id"
            >
              <span class="block font-mono">{{ m.id }}</span>
              <span v-if="m.name" class="block text-xs text-muted-foreground">{{
                m.name
              }}</span>
            </AutocompleteItem>
          </AutocompleteViewport>
          <p
            v-if="matches.length > shown.length"
            class="border-t px-3 py-1.5 text-xs text-muted-foreground"
          >
            {{ formatCount(matches.length - shown.length) }} more: type to
            search.
          </p>
        </AutocompleteContent>
      </AutocompletePortal>
    </AutocompleteRoot>
    <p
      :id="noteId"
      role="status"
      :class="
        cn('text-[13px] text-muted-foreground', failed && 'text-destructive')
      "
      data-testid="judge-run-model-note"
    >
      {{ note }}
    </p>
    <Button
      v-if="failed && !limited && !list.isFetching.value"
      type="button"
      variant="outline"
      size="sm"
      data-testid="judge-run-model-retry"
      @click="readAgain"
      >Read the list again</Button
    >
  </div>
</template>
