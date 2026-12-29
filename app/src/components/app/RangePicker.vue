<script setup lang="ts">
/**
 * The range of the view, in the context bar (`#context-range`): 7 d, 30 d, 60 d, 90 d or a custom
 * range of whole days picked on a calendar. A preset applies at once; a custom range applies with
 * "Apply". The choice is the page's (`setRange`, `setCustomRange`).
 */
import { ref, computed, watch, useId } from "vue";
import { ChevronDown, Loader2Icon } from "@lucide/vue";
import { parseDate, type DateValue } from "@internationalized/date";
import { zoneLabel } from "#shared/format-time";
import type { DateRange } from "reka-ui";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import { RangeCalendar } from "@/components/ui/range-calendar";
import {
  RANGE_PRESETS,
  RANGE_PRESET_LABEL,
  RANGE_PRESET_NAME,
  dayCount,
  fromDateInput,
  isDay,
  rangeText,
  toDateInput,
  toLocalInput,
  type RangePreset,
} from "@/lib/range";

/** Said once, in the tooltip and in the description the button points to. */
const RECEIVED_HINT =
  "The range is by the time the data was received. Data sent with old timestamps counts when it arrives.";
const SCORED_HINT =
  "The range is by the time of the score, whenever its trace was received.";
const uid = useId();
const hintId = `range-hint-${uid}`;
const errorId = `range-error-${uid}`;

const props = defineProps<{
  preset: RangePreset | "custom";
  /** The applied range, ISO 8601 (for the dates on the button and the first dates of the form). */
  range: { from: string; to: string };
  /** The view is reading for this range (after the first wait): the button shows a spinner. */
  loading?: boolean;
  /** What a long read is doing, said left of the button ("Reading the last 90 days…"). */
  step?: string | null;
  /** The page filters by the time of its scores, not by the time the data was received. */
  scored?: boolean;
}>();
const emit = defineEmits<{
  select: [preset: RangePreset];
  /** A custom range of days, `YYYY-MM-DD` both, the last day included. */
  apply: [from: string, to: string];
}>();

const open = ref(false);
const custom = ref(false);
const fromDay = ref("");
const toDay = ref("");

/** The day of a bound as the date input shows it, in the viewer's zone. */
function dayOf(value: string, role: "from" | "to"): string {
  return toDateInput(value, role) || toLocalInput(value, role).slice(0, 10);
}

/** Starts the form from the applied range each time the panel opens. */
watch(open, (now) => {
  if (!now) return;
  custom.value = props.preset === "custom";
  fromDay.value = dayOf(props.range.from, "from");
  toDay.value = dayOf(props.range.to, "to");
});

const triggerText = computed(() =>
  props.preset === "custom"
    ? (rangeText(props.range.from, props.range.to) ?? "Custom range")
    : RANGE_PRESET_LABEL[props.preset],
);

/** The applied range in dates and times (viewer's zone): the one place the page says exactly what it covers. */
const absolute = computed(
  () => rangeText(props.range.from, props.range.to) ?? "",
);
/** Tooltip and description of the button: the dates first, then how the range counts. */
const description = computed(() => {
  const hint = props.scored ? SCORED_HINT : RECEIVED_HINT;
  return absolute.value === "" ? hint : `${absolute.value}. ${hint}`;
});

const ordered = computed(
  () =>
    !isDay(fromDay.value) ||
    !isDay(toDay.value) ||
    fromDay.value <= toDay.value,
);
const complete = computed(() => isDay(fromDay.value) && isDay(toDay.value));
const valid = computed(() => complete.value && ordered.value);
const summary = computed(() => {
  if (!valid.value) return "";
  const text = rangeText(
    fromDateInput(fromDay.value, "from"),
    fromDateInput(toDay.value, "to"),
  );
  const days = dayCount(fromDay.value, toDay.value);
  const zone = zoneLabel(new Date(fromDateInput(toDay.value, "from")));
  return `${text ?? ""} · ${days} ${days === 1 ? "day" : "days"} · ${zone}`;
});

/** The calendar's value: the days of the two inputs that are valid. */
const calendarValue = computed<DateRange>({
  get: () => ({
    start: isDay(fromDay.value) ? parseDate(fromDay.value) : undefined,
    end: isDay(toDay.value) ? parseDate(toDay.value) : undefined,
  }),
  set: (value) => {
    fromDay.value = value.start?.toString() ?? "";
    toDay.value = value.end?.toString() ?? "";
  },
});

/** The month the calendar shows: it follows the dates typed in the inputs. */
const placeholder = ref<DateValue | undefined>();
watch([fromDay, toDay], ([f, t], [oldF]) => {
  const typed = f !== oldF ? f : t;
  if (isDay(typed)) placeholder.value = parseDate(typed);
});

const presetGroup = ref<HTMLElement | null>(null);

/** Arrow keys move the focus between the presets. */
function moveFocus(event: KeyboardEvent): void {
  const steps: Record<string, number> = {
    ArrowDown: 1,
    ArrowRight: 1,
    ArrowUp: -1,
    ArrowLeft: -1,
  };
  const step = steps[event.key] ?? 0;
  const group = presetGroup.value;
  if (step === 0 || group === null) return;
  const items = Array.from(group.querySelectorAll("button"));
  const active = document.activeElement;
  const at = items.findIndex((b) => b === active);
  items[(at + step + items.length) % items.length]?.focus();
  event.preventDefault();
}

function pick(preset: RangePreset): void {
  emit("select", preset);
  open.value = false;
}

function apply(): void {
  if (!valid.value) return;
  emit("apply", fromDay.value, toDay.value);
  open.value = false;
}
</script>

<template>
  <Teleport defer to="#context-range">
    <span
      class="hidden shrink-0 cursor-help text-xs whitespace-nowrap text-muted-foreground lg:inline"
      data-testid="range-hint"
      :title="description"
      >by time {{ scored ? "scored" : "received" }}</span
    >
    <span
      v-if="absolute !== '' && preset !== 'custom'"
      class="hidden shrink-0 text-xs whitespace-nowrap text-muted-foreground tabular-nums 2xl:inline"
      data-testid="range-absolute"
      >{{ absolute }}</span
    >
    <span
      v-if="step"
      class="hidden shrink-0 text-xs whitespace-nowrap text-muted-foreground xl:inline"
      role="status"
      data-testid="range-step"
      >{{ step }}</span
    >
    <span :id="hintId" class="sr-only">{{ description }}</span>
    <Popover v-model:open="open">
      <PopoverTrigger as-child>
        <button
          type="button"
          :class="[
            'inline-flex shrink-0 items-center gap-1 rounded-md border px-2 py-1 text-sm whitespace-nowrap tabular-nums hover:bg-accent',
            loading ? 'border-primary/50' : 'border-border',
          ]"
          :aria-busy="loading === true"
          :aria-describedby="hintId"
          :title="description"
          data-testid="range-picker"
          :data-preset="preset"
        >
          <Loader2Icon
            v-if="loading"
            class="size-3.5 animate-spin text-muted-foreground motion-reduce:animate-none"
            aria-hidden="true"
            data-testid="range-picker-loading"
          />{{ triggerText
          }}<ChevronDown class="size-3.5 text-muted-foreground" />
        </button>
      </PopoverTrigger>
      <PopoverContent
        align="end"
        class="w-[min(22rem,calc(100vw-1rem))] p-0 sm:w-auto"
        role="dialog"
        aria-label="Select time range"
        data-testid="range-panel"
      >
        <div class="flex flex-col sm:flex-row">
          <div
            ref="presetGroup"
            class="flex flex-row flex-wrap gap-1 p-2 sm:w-40 sm:flex-col sm:flex-nowrap"
            role="group"
            aria-label="Presets"
            @keydown="moveFocus"
          >
            <button
              v-for="p in RANGE_PRESETS"
              :key="p"
              type="button"
              class="flex min-h-9 items-center justify-between gap-3 rounded-md px-2.5 py-1.5 text-left text-sm outline-none hover:bg-accent focus-visible:ring-ring/50 focus-visible:ring-3"
              :class="
                preset === p ? 'bg-accent text-accent-foreground' : undefined
              "
              :aria-current="preset === p ? 'true' : undefined"
              :data-testid="`range-${p}`"
              @click="pick(p)"
            >
              <span>{{ RANGE_PRESET_NAME[p] }}</span>
              <span class="text-xs text-muted-foreground tabular-nums">{{
                RANGE_PRESET_LABEL[p]
              }}</span>
            </button>
            <button
              type="button"
              class="flex min-h-9 items-center rounded-md px-2.5 py-1.5 text-left text-sm outline-none hover:bg-accent focus-visible:ring-ring/50 focus-visible:ring-3"
              :class="
                preset === 'custom' || custom
                  ? 'bg-accent text-accent-foreground'
                  : undefined
              "
              :aria-current="preset === 'custom' ? 'true' : undefined"
              :aria-expanded="custom"
              :aria-controls="custom ? 'range-custom-panel' : undefined"
              data-testid="range-custom"
              @click="custom = true"
            >
              Custom range
            </button>
          </div>
          <div
            v-if="custom"
            id="range-custom-panel"
            class="flex flex-col gap-3 border-t border-border p-3 sm:border-t-0 sm:border-l"
            data-testid="range-custom-panel"
          >
            <RangeCalendar
              v-model="calendarValue"
              v-model:placeholder="placeholder"
              locale="en-GB"
              :week-starts-on="1"
              fixed-weeks
              initial-focus
              data-testid="range-calendar"
            />
            <div class="grid grid-cols-2 gap-2">
              <div class="flex flex-col gap-1">
                <Label for="range-from" class="text-xs">From</Label>
                <Input
                  id="range-from"
                  v-model="fromDay"
                  type="date"
                  class="h-9 px-2 text-sm"
                  :aria-invalid="!ordered"
                  :aria-describedby="ordered ? undefined : errorId"
                  data-testid="range-from"
                />
              </div>
              <div class="flex flex-col gap-1">
                <Label for="range-to" class="text-xs">To</Label>
                <Input
                  id="range-to"
                  v-model="toDay"
                  type="date"
                  class="h-9 px-2 text-sm"
                  :aria-invalid="!ordered"
                  :aria-describedby="ordered ? undefined : errorId"
                  data-testid="range-to"
                />
              </div>
            </div>
            <p
              v-if="!ordered"
              :id="errorId"
              role="alert"
              class="text-xs text-destructive"
              data-testid="range-error"
            >
              Start must not be after the end.
            </p>
            <p
              v-else
              class="min-h-4 text-xs text-muted-foreground tabular-nums"
              aria-live="polite"
              data-testid="range-summary"
            >
              {{ summary }}
            </p>
            <div class="flex justify-end gap-2">
              <Button
                variant="ghost"
                size="sm"
                data-testid="range-cancel"
                @click="open = false"
                >Cancel</Button
              >
              <Button
                size="sm"
                :disabled="!valid"
                data-testid="range-apply"
                @click="apply"
                >Apply</Button
              >
            </div>
          </div>
        </div>
      </PopoverContent>
    </Popover>
  </Teleport>
</template>
