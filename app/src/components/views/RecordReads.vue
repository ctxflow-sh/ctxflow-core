<script setup lang="ts">
/** The turns that read a record, latest first: the turn, the tool call, the version it got and when. */

import { RouterLink } from "vue-router";
import { turnLabel } from "#shared/display-name";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { Badge } from "@/components/ui/badge";
import PanelHeader from "@/components/views/PanelHeader.vue";
import { formatDateTime } from "@/lib/format";
import { writtenVersion } from "@/lib/operation-text";
import type { RecordsRecordRead as RecordRead } from "@/generated/api/types.gen";

const pathOf = useEnvPathOf();
defineProps<{ total: number; items: readonly RecordRead[] }>();
</script>

<template>
  <section data-testid="record-reads">
    <PanelHeader title="Reads" :count="total" />
    <ul class="divide-y divide-border">
      <li
        v-for="(r, i) in items"
        :key="`${r.turnRef}-${i}`"
        class="flex flex-wrap items-baseline gap-x-3 px-3.5 py-1.5 text-[13px]"
        data-testid="record-read"
      >
        <RouterLink
          :to="pathOf(`turns/${r.turnRef}`)"
          class="text-primary underline-offset-2 hover:underline"
          >{{ turnLabel(r.turnSeq) }}</RouterLink
        >
        <span>{{ r.tool }}</span>
        <Badge
          v-if="r.version !== null"
          variant="secondary"
          data-testid="record-read-version"
          >{{ writtenVersion(r.version) }}</Badge
        >
        <span class="ml-auto text-xs text-muted-foreground">{{
          formatDateTime(r.readAt)
        }}</span>
      </li>
    </ul>
  </section>
</template>
