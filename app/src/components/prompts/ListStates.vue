<script setup lang="ts">
/** The loading, failure, empty and "there is more" states around the rows of a paged list (the default slot). */
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

defineProps<{
  loading: boolean;
  failed: boolean;
  count: number;
  hasMore: boolean;
  loadingMore: boolean;
  /** What the rows are, for the failure: "the versions". */
  what: string;
  empty: string;
  more: string;
  testid: string;
}>();
defineEmits<{ retry: []; more: [] }>();
</script>

<template>
  <div class="contents">
    <div
      v-if="loading"
      class="flex flex-col gap-2 p-4"
      aria-busy="true"
      :data-testid="`${testid}-loading`"
    >
      <span class="sr-only">Loading…</span>
      <Skeleton v-for="n in 2" :key="n" class="h-10 w-full" />
    </div>
    <ViewError
      v-else-if="failed && count === 0"
      class="m-4"
      :what="what"
      @retry="$emit('retry')"
    />
    <PanelEmpty v-else-if="count === 0" :data-testid="`${testid}-empty`">{{
      empty
    }}</PanelEmpty>
    <template v-else>
      <slot />
      <ViewError v-if="failed" compact :what="what" @retry="$emit('retry')" />
      <div v-if="hasMore" class="border-b border-border px-4 py-2">
        <Button
          variant="outline"
          size="sm"
          :disabled="loadingMore"
          :data-testid="`${testid}-more`"
          @click="$emit('more')"
          >{{ loadingMore ? "Loading…" : more }}</Button
        >
      </div>
    </template>
  </div>
</template>
