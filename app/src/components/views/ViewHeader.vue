<script setup lang="ts">
/**
 * Header of a view: a 1-2 word title, an optional (i) with what the view is, and an action slot.
 * From md up it renders in the context bar (`#context-title`); below md it renders inline at the
 * top of the page, as a compact bar of its own.
 */
import { useSidebar } from "@/components/ui/sidebar";
import InfoPopover from "@/components/views/InfoPopover.vue";

withDefaults(defineProps<{ title: string; info?: string; testid?: string }>(), {
  info: undefined,
  testid: "view-title",
});

/** Same breakpoint as the sidebar sheet (below md). */
const { isMobile } = useSidebar();
</script>

<template>
  <Teleport defer to="#context-title" :disabled="isMobile">
    <div
      :class="
        isMobile
          ? 'mb-4 flex flex-wrap items-center justify-between gap-3 border-b border-border py-3 in-[[data-page-edge]]:px-4 [.flex>&]:mb-0'
          : 'contents'
      "
    >
      <span v-if="!isMobile" class="text-muted-foreground/60" aria-hidden="true"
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
        :class="[
          'flex items-center gap-2',
          isMobile ? '' : 'ml-2 min-w-0 overflow-hidden',
        ]"
      >
        <slot />
      </div>
    </div>
  </Teleport>
</template>
