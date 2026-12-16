<script setup lang="ts">
/**
 * A single-choice group of rounded chips, each with an optional count: the filter and small-grouping
 * control of the views (group by, kinds). An option with `to` is a link (navigation: the choice lives in
 * the URL, the chosen one has `aria-current`, the group is a plain `group`). Without `to` the group is a
 * `radiogroup` of `radio` buttons (`aria-checked`, roving tabindex, arrow keys move and choose) and it emits `select`.
 * Tabs that switch a whole page view stay underline tabs ({@link LinkTabs}).
 */
import { computed, ref } from "vue";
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

const root = ref<HTMLElement | null>(null);
const radios = computed(() => props.options.every((o) => o.to === undefined));
/** Id of the radio that takes the tab stop: the chosen one, else the first. */
const stopId = computed(
  () =>
    props.options.find((o) => o.id === props.current)?.id ??
    props.options[0]?.id,
);

/** Arrow keys, Home and End move to another radio and choose it. */
function onKeydown(event: KeyboardEvent): void {
  const steps: Record<string, number> = {
    ArrowRight: 1,
    ArrowDown: 1,
    ArrowLeft: -1,
    ArrowUp: -1,
  };
  const items = Array.from(
    root.value?.querySelectorAll<HTMLElement>('[role="radio"]') ?? [],
  );
  const at = items.findIndex((el) => el === document.activeElement);
  if (!radios.value || items.length === 0 || at < 0) return;
  const step = steps[event.key];
  let next: number;
  if (event.key === "Home") next = 0;
  else if (event.key === "End") next = items.length - 1;
  else if (step !== undefined) next = (at + step + items.length) % items.length;
  else return;
  event.preventDefault();
  items[next]?.focus();
  items[next]?.click();
}

function testidOf(o: ChipOption): string {
  return o.testid ?? `${props.itemTestid ?? ""}${o.id}`;
}
</script>

<template>
  <div
    ref="root"
    :role="radios ? 'radiogroup' : 'group'"
    :class="['flex items-center gap-1.5', wrap ? 'flex-wrap' : 'shrink-0']"
    :aria-label="label"
    :data-testid="testid"
    @keydown="onKeydown"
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
        :role="radios ? 'radio' : undefined"
        :aria-checked="radios ? current === o.id : undefined"
        :aria-pressed="radios ? undefined : current === o.id"
        :tabindex="radios ? (o.id === stopId ? 0 : -1) : undefined"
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
