<script setup lang="ts">
/** Newer / older controls for keyset (cursor) pagination: the API has no page numbers or totals. */
import { ChevronLeft, ChevronRight } from "@lucide/vue";
import { Button } from "@/components/ui/button";

withDefaults(
  defineProps<{
    /** Rows on this page. */
    shown: number;
    hasNewer: boolean;
    hasOlder: boolean;
    /** What the rows are, e.g. "conversations". */
    noun: string;
    /** How the rows are ordered. */
    order?: string;
  }>(),
  { order: "newest first" },
);
defineEmits<{ newer: []; older: [] }>();
</script>

<template>
  <div
    class="flex items-center justify-between pt-3 text-sm text-muted-foreground"
    data-testid="pagination"
  >
    <span data-testid="pagination-count"
      >{{ shown }} {{ noun }} · {{ order }}</span
    >
    <div class="flex gap-2">
      <Button
        variant="outline"
        size="sm"
        :disabled="!hasNewer"
        data-testid="pagination-newer"
        @click="$emit('newer')"
      >
        <ChevronLeft /> Newer
      </Button>
      <Button
        variant="outline"
        size="sm"
        :disabled="!hasOlder"
        data-testid="pagination-older"
        @click="$emit('older')"
      >
        Older <ChevronRight />
      </Button>
    </div>
  </div>
</template>
