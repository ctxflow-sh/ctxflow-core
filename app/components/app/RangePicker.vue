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

defineProps<{ preset: RangePreset | "custom" }>();
defineEmits<{ select: [preset: RangePreset] }>();
</script>

<template>
  <ClientOnly>
    <Teleport defer to="#context-range">
      <DropdownMenu>
        <DropdownMenuTrigger as-child>
          <button
            type="button"
            class="inline-flex shrink-0 items-center gap-1 rounded-md border border-border px-2 py-1 text-sm whitespace-nowrap tabular-nums hover:bg-accent"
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
