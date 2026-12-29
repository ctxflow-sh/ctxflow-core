<script setup lang="ts">
/**
 * The frame of a data view of an environment: its loading and failure states, the range picker, the
 * header (actions in the `header` slot), the note of the call window and, behind the gate of the
 * environment, the view itself.
 */
import RangePicker from "@/components/app/RangePicker.vue";
import EdgePage from "@/components/app/EdgePage.vue";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import WindowNote from "@/components/views/WindowNote.vue";
import type { EnvironmentView } from "@/composables/useEnvironmentView";
import type { useViewLoading } from "@/composables/useViewLoading";

withDefaults(
  defineProps<{
    env: EnvironmentView;
    loading: ReturnType<typeof useViewLoading>;
    title: string;
    info?: string;
    /** The panels of the view scroll inside it (see `EdgePage`). */
    workspace?: boolean;
    note?: string | null;
  }>(),
  { info: undefined, note: null },
);
</script>

<template>
  <EnvironmentBoundary :env="env">
    <EdgePage :workspace="workspace">
      <RangePicker
        :preset="env.rangePreset.value"
        :range="env.range.value"
        v-bind="loading.picker.value"
        @select="env.setRange"
        @apply="env.setCustomRange"
      />
      <ViewHeader :title="title" :info="info">
        <template v-if="$slots.header" #default>
          <slot name="header" />
        </template>
      </ViewHeader>
      <WindowNote :note="note" class="mx-3 mt-3" />
      <EnvironmentGate
        :state="env.state.value"
        :loading="loading"
        :caps="env.caps.value"
        :keys-href="env.keysHref"
        :keys="env.keys.value"
        @check="env.recheck"
      >
        <slot />
      </EnvironmentGate>
    </EdgePage>
  </EnvironmentBoundary>
</template>
