<script setup lang="ts">
/**
 * The range of the view, in the context bar (`#context-range`): 24 h, 7 d, 30 d or all time. A
 * `?from&to` range (a drill-down) shows as "Custom". The choice is the page's (`setRange`).
 */
import { ChevronDown } from "@lucide/vue";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  RANGE_PRESETS,
  RANGE_PRESET_LABEL,
  type RangePreset,
} from "@/lib/range";

/** Said once, in the tooltip and in the description the button points to. */
const RECEIVED_HINT =
  "The range is by the time the data was received. Data sent with old timestamps counts when it arrives.";
const hintId = `range-hint-${useId()}`;

defineProps<{ preset: RangePreset | "custom" }>();
defineEmits<{ select: [preset: RangePreset] }>();
</script>

<template>
  <ClientOnly>
    <Teleport defer to="#context-range">
      <span
        class="hidden shrink-0 cursor-help text-xs whitespace-nowrap text-muted-foreground sm:inline"
        data-testid="range-hint"
        :title="RECEIVED_HINT"
        >by time received</span
      >
      <span :id="hintId" class="sr-only">{{ RECEIVED_HINT }}</span>
      <DropdownMenu>
        <DropdownMenuTrigger as-child>
          <button
            type="button"
            class="inline-flex shrink-0 items-center gap-1 rounded-md border border-border px-2 py-1 text-sm whitespace-nowrap tabular-nums hover:bg-accent"
            :aria-describedby="hintId"
            :title="RECEIVED_HINT"
            data-testid="range-picker"
            :data-preset="preset"
          >
            {{ preset === "custom" ? "Custom" : RANGE_PRESET_LABEL[preset]
            }}<ChevronDown class="size-3.5 text-muted-foreground" />
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem
            v-for="p in RANGE_PRESETS"
            :key="p"
            :data-testid="`range-${p}`"
            @select="$emit('select', p)"
            >{{ RANGE_PRESET_LABEL[p] }}</DropdownMenuItem
          >
        </DropdownMenuContent>
      </DropdownMenu>
    </Teleport>
  </ClientOnly>
</template>
