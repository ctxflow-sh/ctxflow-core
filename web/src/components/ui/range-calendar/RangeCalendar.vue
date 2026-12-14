<script setup lang="ts">
import type { RangeCalendarRootEmits, RangeCalendarRootProps } from "reka-ui";
import type { HTMLAttributes } from "vue";
import { ChevronLeft, ChevronRight } from "@lucide/vue";
import { reactiveOmit } from "@vueuse/core";
import {
  RangeCalendarCell,
  RangeCalendarCellTrigger,
  RangeCalendarGrid,
  RangeCalendarGridBody,
  RangeCalendarGridHead,
  RangeCalendarGridRow,
  RangeCalendarHeadCell,
  RangeCalendarHeader,
  RangeCalendarHeading,
  RangeCalendarNext,
  RangeCalendarPrev,
  RangeCalendarRoot,
  useForwardPropsEmits,
} from "reka-ui";
import { cn } from "@/lib/utils";

const props = defineProps<
  RangeCalendarRootProps & { class?: HTMLAttributes["class"] }
>();
const emits = defineEmits<RangeCalendarRootEmits>();

const delegatedProps = reactiveOmit(props, "class");
const forwarded = useForwardPropsEmits(delegatedProps, emits);

const navButton =
  "inline-flex size-8 items-center justify-center rounded-md text-muted-foreground outline-none hover:bg-accent hover:text-accent-foreground focus-visible:ring-ring/50 focus-visible:ring-3 disabled:pointer-events-none disabled:opacity-50";
</script>

<template>
  <RangeCalendarRoot
    v-slot="{ grid, weekDays }"
    data-slot="range-calendar"
    :class="cn('w-fit', props.class)"
    v-bind="forwarded"
  >
    <RangeCalendarHeader class="flex items-center justify-between pb-2">
      <RangeCalendarPrev :class="navButton">
        <ChevronLeft class="size-4" />
      </RangeCalendarPrev>
      <RangeCalendarHeading class="text-sm font-medium" />
      <RangeCalendarNext :class="navButton">
        <ChevronRight class="size-4" />
      </RangeCalendarNext>
    </RangeCalendarHeader>

    <RangeCalendarGrid
      v-for="month in grid"
      :key="month.value.toString()"
      class="w-full border-collapse"
    >
      <RangeCalendarGridHead>
        <RangeCalendarGridRow class="flex">
          <RangeCalendarHeadCell
            v-for="day in weekDays"
            :key="day"
            class="w-9 text-[0.75rem] font-normal text-muted-foreground"
          >
            {{ day }}
          </RangeCalendarHeadCell>
        </RangeCalendarGridRow>
      </RangeCalendarGridHead>
      <RangeCalendarGridBody>
        <RangeCalendarGridRow
          v-for="(weekDates, index) in month.rows"
          :key="`weekDate-${index}`"
          class="mt-1 flex w-full"
        >
          <RangeCalendarCell
            v-for="weekDate in weekDates"
            :key="weekDate.toString()"
            :date="weekDate"
            class="relative size-9 p-0 text-center text-sm focus-within:relative focus-within:z-20 has-data-[selected]:bg-accent first:has-data-[selected]:rounded-l-md last:has-data-[selected]:rounded-r-md has-data-[selection-end]:rounded-r-md has-data-[selection-start]:rounded-l-md"
          >
            <RangeCalendarCellTrigger
              :day="weekDate"
              :month="month.value"
              class="inline-flex size-9 items-center justify-center rounded-md text-sm font-normal tabular-nums outline-none hover:bg-accent focus-visible:ring-ring/50 focus-visible:ring-3 data-[disabled]:pointer-events-none data-[disabled]:opacity-50 data-[outside-view]:text-muted-foreground data-[outside-view]:opacity-50 data-[selected]:text-accent-foreground data-[selection-end]:bg-primary data-[selection-end]:text-primary-foreground data-[selection-start]:bg-primary data-[selection-start]:text-primary-foreground data-[today]:ring-1 data-[today]:ring-primary data-[unavailable]:text-muted-foreground data-[unavailable]:line-through"
            />
          </RangeCalendarCell>
        </RangeCalendarGridRow>
      </RangeCalendarGridBody>
    </RangeCalendarGrid>
  </RangeCalendarRoot>
</template>
