<script setup lang="ts">
/**
 * Header of a view: a 1-2 word title, an optional (i) with what the view is, and an action slot.
 * From md up the title renders in the context bar (`#context-title`); below md it renders inline at the
 * top of the page, as a compact bar of its own. The actions go to the context bar only from `xl`, where
 * they fit; between md and xl they sit in a row of their own under it.
 */
import { useMediaQuery } from "@vueuse/core";
import { Comment, Fragment, isVNode, useSlots, type VNode } from "vue";
import { useSidebar } from "@/components/ui/sidebar";
import InfoPopover from "@/components/views/InfoPopover.vue";

withDefaults(defineProps<{ title: string; info?: string; testid?: string }>(), {
  info: undefined,
  testid: "view-title",
});

const slots = useSlots();
/** Whether a node renders something: not a comment, not an empty `v-if` or an empty fragment. */
function renders(node: VNode): boolean {
  if (node.type === Comment) return false;
  if (node.type === Fragment)
    return (
      Array.isArray(node.children) &&
      node.children.some((child) => !isVNode(child) || renders(child))
    );
  return true;
}
/** The action slot has content to show (an empty slot leaves no row). */
const hasActions = (): boolean => slots.default?.().some(renders) ?? false;

/** Same breakpoint as the sidebar sheet (below md). */
const { isMobile } = useSidebar();
/** From this width the actions fit in the context bar next to the title. */
const barFits = useMediaQuery("(min-width: 1280px)");
</script>

<template>
  <div class="contents">
    <Teleport defer to="#context-title" :disabled="isMobile">
      <div
        :class="
          isMobile
            ? 'flex flex-wrap items-center justify-between gap-3 border-b border-border px-4 py-3'
            : 'contents'
        "
      >
        <span
          v-if="!isMobile"
          class="text-muted-foreground/60"
          aria-hidden="true"
          >/</span
        >
        <h1
          :class="[
            'flex min-w-0 items-center gap-2 font-semibold',
            isMobile
              ? 'text-lg tracking-[-0.02em]'
              : 'max-w-[14rem] shrink-0 text-sm whitespace-nowrap',
          ]"
          :data-testid="testid"
        >
          <span class="truncate" :title="title">{{ title }}</span>
          <InfoPopover
            v-if="info"
            :label="title"
            :text="info"
            testid="view-title-info"
          />
        </h1>
        <div
          v-if="isMobile || barFits"
          :class="[
            'flex items-center gap-2',
            isMobile ? '' : 'ml-2 min-w-0 overflow-x-clip py-0.5',
          ]"
        >
          <slot />
        </div>
      </div>
    </Teleport>
    <div
      v-if="!isMobile && !barFits && hasActions()"
      class="flex shrink-0 flex-wrap items-center gap-2 border-b border-border px-4 py-2"
    >
      <slot />
    </div>
  </div>
</template>
