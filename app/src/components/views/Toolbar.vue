<script setup lang="ts">
/**
 * One fixed 40 px row under the page bar: tabs on the left (`leading`), filters, actions on the right
 * (`trailing`). From `md` the items sit in the row (it scrolls sideways before `lg`). Below `md` the
 * `filters` slot leaves the row and opens in a bottom sheet from a "Filters" button; only one copy of
 * the slot is in the page at a time, so its test ids stay unique. The slot gets `inSheet` to stack its fields.
 */
import { SlidersHorizontal } from "@lucide/vue";
import { useMediaQuery } from "@vueuse/core";
import { Button } from "@/components/ui/button";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from "@/components/ui/sheet";

withDefaults(
  defineProps<{
    /** Active filters: the number on the Filters button. */
    activeCount?: number;
    /** Title of the sheet, also the name of its button. */
    filtersLabel?: string;
    /** `data-testid` of the Filters button below `md`. */
    openTestid?: string;
    /** `data-testid` of the sheet. */
    sheetTestid?: string;
  }>(),
  {
    activeCount: 0,
    filtersLabel: "Filters",
    openTestid: "filters-open",
    sheetTestid: "filters-sheet",
  },
);
const sheetOpen = defineModel<boolean>("open", { default: false });
const isMd = useMediaQuery("(min-width: 768px)");
</script>

<template>
  <div
    class="flex h-10 shrink-0 items-center gap-2 overflow-x-auto border-b border-border px-3"
    role="region"
    aria-label="Filters and actions"
    data-testid="toolbar"
  >
    <div v-if="$slots.leading" class="flex shrink-0 items-center gap-2">
      <slot name="leading" />
    </div>
    <template v-if="$slots.filters">
      <div v-if="isMd" class="flex shrink-0 items-center gap-2">
        <slot name="filters" :in-sheet="false" />
      </div>
      <Sheet v-else v-model:open="sheetOpen">
        <SheetTrigger as-child>
          <Button
            variant="outline"
            size="sm"
            class="shrink-0"
            :data-testid="openTestid"
          >
            <SlidersHorizontal class="size-4" aria-hidden="true" />{{
              filtersLabel
            }}
            <span
              v-if="activeCount > 0"
              class="rounded-full bg-accent px-1.5 text-xs text-primary"
              data-testid="filters-count"
              >{{ activeCount }}</span
            >
          </Button>
        </SheetTrigger>
        <SheetContent
          side="bottom"
          class="max-h-[85dvh] gap-0 overflow-y-auto rounded-t-2xl"
          :data-testid="sheetTestid"
        >
          <SheetHeader>
            <SheetTitle>{{ filtersLabel }}</SheetTitle>
            <SheetDescription class="sr-only"
              >Narrow the list.</SheetDescription
            >
          </SheetHeader>
          <div class="flex flex-col gap-4 px-4 pb-6">
            <slot name="filters" :in-sheet="true" />
          </div>
        </SheetContent>
      </Sheet>
    </template>
    <div
      v-if="$slots.trailing"
      class="ml-auto flex shrink-0 items-center gap-2"
    >
      <slot name="trailing" />
    </div>
  </div>
</template>
