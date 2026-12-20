<script setup lang="ts">
import type { TabsTriggerProps } from "reka-ui";
import type { HTMLAttributes } from "vue";
import { reactiveOmit } from "@vueuse/core";
import { inject, ref } from "vue";
import { cn } from "@/lib/utils";
import { TABS_VARIANT_KEY } from "./context";
import { TabsTrigger, useForwardProps } from "reka-ui";

const props = defineProps<
  TabsTriggerProps & { class?: HTMLAttributes["class"] }
>();

const delegatedProps = reactiveOmit(props, "class");

const forwardedProps = useForwardProps(delegatedProps);
const variant = inject(TABS_VARIANT_KEY, ref("default"));

const PILL =
  "data-[state=active]:bg-card data-[state=active]:text-foreground focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:outline-ring text-muted-foreground inline-flex flex-1 items-center justify-center gap-1.5 rounded-[calc(var(--radius)-5px)] border border-transparent px-3.5 py-1.75 text-[13px] font-medium whitespace-nowrap transition-[color,box-shadow] focus-visible:ring-3 focus-visible:outline-1 disabled:pointer-events-none disabled:opacity-50 data-[state=active]:shadow-[0_1px_2px_rgba(0,0,0,.25)] [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4";
const UNDERLINE =
  "relative inline-flex h-9 flex-none items-center justify-center gap-1.5 rounded-md border-0 px-2.5 text-[13px] font-medium whitespace-nowrap text-muted-foreground transition-colors hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50 focus-visible:outline-none disabled:pointer-events-none disabled:opacity-50 data-[state=active]:text-foreground after:absolute after:inset-x-2 after:-bottom-0.5 after:h-0.5 after:rounded-full after:bg-primary after:opacity-0 data-[state=active]:after:opacity-100 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4";
</script>

<template>
  <TabsTrigger
    data-slot="tabs-trigger"
    :class="cn(variant === 'underline' ? UNDERLINE : PILL, props.class)"
    v-bind="forwardedProps"
  >
    <slot />
  </TabsTrigger>
</template>
