<script setup lang="ts">
/** The loading, failure, empty and "there is more" states around the rows of a paged list (the default slot). */
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import type { CursorList } from "@/composables/useCursorList";

defineProps<{
  list: CursorList<unknown>;
  /** What the rows are, for the failure: "the versions". */
  what: string;
  empty: string;
  more: string;
  testid: string;
}>();
</script>

<template>
  <div class="contents">
    <div
      v-if="list.loading.value"
      class="flex flex-col gap-2 p-4"
      aria-busy="true"
      :data-testid="`${testid}-loading`"
    >
      <span class="sr-only">Loading…</span>
      <Skeleton v-for="n in 2" :key="n" class="h-10 w-full" />
    </div>
    <ViewError
      v-else-if="list.failed.value && list.items.value.length === 0"
      class="m-4"
      :what="what"
      @retry="list.retry()"
    />
    <PanelEmpty
      v-else-if="list.items.value.length === 0"
      :data-testid="`${testid}-empty`"
      >{{ empty }}</PanelEmpty
    >
    <template v-else>
      <slot />
      <ViewError
        v-if="list.failed.value"
        compact
        :what="what"
        @retry="list.retry()"
      />
      <div v-if="list.hasMore.value" class="border-b border-border px-4 py-2">
        <Button
          variant="outline"
          size="sm"
          :disabled="list.loadingMore.value"
          :data-testid="`${testid}-more`"
          @click="list.fetchMore()"
          >{{ list.loadingMore.value ? "Loading…" : more }}</Button
        >
      </div>
    </template>
  </div>
</template>
