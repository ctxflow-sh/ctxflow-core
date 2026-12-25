<script setup lang="ts">
/** A filter button that opens the values there are for it (from its data) and picks one, or none. */
import { ref } from "vue";
import { Check, ChevronDown } from "@lucide/vue";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";

defineProps<{
  /** Name of the filter on the button: "Pipeline". */
  label: string;
  /** Values to offer, sorted. */
  values: readonly string[];
  /** The value in use; `""` when none. */
  current: string;
  /** Text of the entry that clears the filter: "Any pipeline". */
  anyLabel: string;
  /** `data-testid` of the button; the entries add `-option`. */
  testid: string;
  /** What an entry reads, when it is not the value itself. */
  labelOf?: (value: string) => string;
  /** Says that the values could not be read, with a Retry. */
  failure?: string;
}>();
const emit = defineEmits<{ pick: [value: string]; retry: [] }>();
const open = ref(false);
const anyEntry = ref<HTMLButtonElement | null>(null);
/** Retry goes away with the failure: the focus moves to the entry that is always there. */
function retry(): void {
  anyEntry.value?.focus();
  emit("retry");
}
function pick(value: string): void {
  open.value = false;
  emit("pick", value);
}
const ENTRY =
  "flex items-center justify-between gap-2 rounded px-2 py-1.5 text-left text-sm hover:bg-accent";
</script>

<template>
  <Popover v-model:open="open">
    <PopoverTrigger as-child>
      <button
        type="button"
        class="inline-flex h-7 shrink-0 items-center gap-1 rounded-md border border-border px-2 text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
        :data-testid="testid"
      >
        {{ label }}<ChevronDown class="size-3.5" aria-hidden="true" />
      </button>
    </PopoverTrigger>
    <PopoverContent
      align="start"
      class="flex max-h-72 w-64 flex-col gap-0.5 overflow-y-auto p-1"
    >
      <button
        ref="anyEntry"
        type="button"
        :class="ENTRY"
        :data-testid="`${testid}-option`"
        data-value=""
        @click="pick('')"
      >
        {{ anyLabel }}
        <Check v-if="current === ''" class="size-3.5" aria-hidden="true" />
      </button>
      <p
        v-if="failure"
        role="alert"
        class="px-2 py-1.5 text-xs text-destructive"
      >
        {{ failure }}
        <button type="button" class="underline" @click="retry">Retry</button>
      </p>
      <button
        v-for="v in values"
        :key="v"
        type="button"
        :class="ENTRY"
        :aria-current="current === v ? 'true' : undefined"
        :data-testid="`${testid}-option`"
        :data-value="v"
        @click="pick(v)"
      >
        <span class="min-w-0 truncate">{{ labelOf?.(v) ?? v }}</span>
        <Check v-if="current === v" class="size-3.5" aria-hidden="true" />
      </button>
    </PopoverContent>
  </Popover>
</template>
