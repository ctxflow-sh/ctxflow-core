<script setup lang="ts">
import type { SelectItemProps } from "reka-ui";
import type { HTMLAttributes } from "vue";
import { useId } from "vue";
import { Check } from "@lucide/vue";
import { reactiveOmit } from "@vueuse/core";
import { cn } from "@/lib/utils";
import {
  SelectItem,
  SelectItemIndicator,
  SelectItemText,
  useForwardProps,
} from "reka-ui";

const props = defineProps<
  SelectItemProps & {
    class?: HTMLAttributes["class"];
    /** Secondary line under the label. Not part of the selected value shown in the trigger. */
    description?: string;
  }
>();

const delegatedProps = reactiveOmit(props, "class", "description");

const descriptionId = useId();
const forwardedProps = useForwardProps(delegatedProps);
</script>

<template>
  <SelectItem
    data-slot="select-item"
    v-bind="forwardedProps"
    :text-value="textValue ?? (typeof value === 'string' ? value : undefined)"
    :aria-describedby="description ? descriptionId : undefined"
    :class="
      cn(
        `focus:bg-accent focus:text-accent-foreground [&_svg:not([class*='text-'])]:text-muted-foreground relative flex w-full cursor-default items-center gap-2 rounded-sm py-1.5 pr-8 pl-2 text-sm outline-hidden select-none data-[disabled]:pointer-events-none data-[disabled]:opacity-50 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4 *:[span]:last:flex *:[span]:last:items-center *:[span]:last:gap-2`,
        props.class,
      )
    "
  >
    <span class="absolute right-2 flex size-3.5 items-center justify-center">
      <SelectItemIndicator>
        <slot name="indicator-icon">
          <Check class="size-4" />
        </slot>
      </SelectItemIndicator>
    </span>

    <div v-if="description" class="flex min-w-0 flex-col gap-0.5">
      <SelectItemText>
        <slot />
      </SelectItemText>
      <span
        :id="descriptionId"
        aria-hidden="true"
        data-slot="select-item-description"
        class="text-xs whitespace-normal text-muted-foreground"
        >{{ description }}</span
      >
    </div>
    <SelectItemText v-else>
      <slot />
    </SelectItemText>
  </SelectItem>
</template>
