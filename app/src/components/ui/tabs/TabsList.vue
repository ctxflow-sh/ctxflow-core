<script setup lang="ts">
import type { TabsListProps } from "reka-ui";
import type { HTMLAttributes } from "vue";
import { reactiveOmit } from "@vueuse/core";
import { provide, toRef } from "vue";
import { cn } from "@/lib/utils";
import { TABS_VARIANT_KEY, type TabsVariant } from "./context";
import { TabsList } from "reka-ui";

const props = defineProps<
  TabsListProps & { class?: HTMLAttributes["class"]; variant?: TabsVariant }
>();

const delegatedProps = reactiveOmit(props, "class", "variant");
const variant = toRef(() => props.variant ?? "default");
provide(TABS_VARIANT_KEY, variant);
</script>

<template>
  <TabsList
    data-slot="tabs-list"
    v-bind="delegatedProps"
    :class="
      cn(
        variant === 'underline'
          ? 'text-muted-foreground flex h-9 w-max items-center gap-1 rounded-none bg-transparent p-0'
          : 'bg-muted text-muted-foreground inline-flex h-auto w-fit items-center justify-center gap-1 rounded-md p-1',
        props.class,
      )
    "
  >
    <slot />
  </TabsList>
</template>
