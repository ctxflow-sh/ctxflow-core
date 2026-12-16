<script setup lang="ts">
/**
 * A single-choice group of rounded chips, each with an optional count: the filter and small-grouping
 * control of the views (group by, kinds). An option with `to` is a link (the choice lives in the URL, the
 * chosen one has `aria-current`); without `to` it is a button (`aria-pressed`) and the group emits `select`.
 * Tabs that switch a whole page view stay underline tabs ({@link LinkTabs}).
 */
import { RouterLink } from "vue-router";
import type { RouteLocationRaw } from "vue-router";
import { chipClass } from "@/lib/chip";

export interface ChipOption {
  id: string;
  label: string;
  /** Number shown after the label; none when null or absent. */
  count?: number | null;
  /** Route of a link chip; a chip without it is a button. */
  to?: RouteLocationRaw;
  /** `data-testid` of this chip; defaults to `itemTestid` followed by the id. */
  testid?: string;
}

const props = defineProps<{
  options: ReadonlyArray<ChipOption>;
  /** Id of the chosen option; null when none is. */
  current: string | null;
  /** Accessible name of the group. */
  label: string;
  /** `data-testid` of the group. */
  testid: string;
  /** Prefix of each chip's `data-testid`; the option id follows. */
  itemTestid?: string;
  /** Wrap onto several lines (in a page body) instead of staying on one row of a toolbar. */
  wrap?: boolean;
}>();
defineEmits<{ select: [id: string] }>();

function testidOf(o: ChipOption): string {
  return o.testid ?? `${props.itemTestid ?? ""}${o.id}`;
}
</script>

<template>
  <div
    role="group"
    :class="['flex items-center gap-1.5', wrap ? 'flex-wrap' : 'shrink-0']"
    :aria-label="label"
    :data-testid="testid"
  >
    <template v-for="o in options" :key="o.id">
      <RouterLink
        v-if="o.to !== undefined"
        :to="o.to"
        :class="chipClass(current === o.id)"
        :aria-current="current === o.id ? 'true' : undefined"
        :data-testid="testidOf(o)"
        :data-value="o.id"
        >{{ o.label
        }}<span
          v-if="o.count !== undefined && o.count !== null"
          class="tabular-nums text-muted-foreground"
          >{{ o.count }}</span
        ></RouterLink
      >
      <button
        v-else
        type="button"
        :class="chipClass(current === o.id)"
        :aria-pressed="current === o.id"
        :data-testid="testidOf(o)"
        :data-value="o.id"
        @click="$emit('select', o.id)"
      >
        {{ o.label
        }}<span
          v-if="o.count !== undefined && o.count !== null"
          class="tabular-nums text-muted-foreground"
          >{{ o.count }}</span
        >
      </button>
    </template>
  </div>
</template>
