<script setup lang="ts">
/** Shows the empty-project or waiting state instead of the view while the environment has no data. */
import type { EnvironmentCapabilities } from "#shared/capabilities";
import EmptyProject from "@/components/views/EmptyProject.vue";
import KeyRejection from "@/components/views/KeyRejection.vue";
import WaitingForData from "@/components/views/WaitingForData.vue";
import { latestRejection } from "@/lib/api-keys";
import type { ApiKeySummary } from "~~/shared/tenancy";

const props = defineProps<{
  /** `empty`: no key traffic; `waiting`: key created, no span yet; anything else renders the view. */
  state: string;
  caps: EnvironmentCapabilities;
  keysHref: string;
  /** Keys of the environment: a recent 401 is shown instead of only "waiting". */
  keys?: ApiKeySummary[];
}>();
defineEmits<{ check: [] }>();

// Only while there is no data: once data flows, an old 401 is not news.
const rejection = computed(() =>
  props.state === "empty" || props.state === "waiting"
    ? latestRejection(props.keys ?? [])
    : null,
);
</script>

<template>
  <div
    v-if="rejection"
    class="mb-4 flex flex-wrap items-center gap-2 rounded-lg border border-border bg-card px-4 py-3 text-sm"
    data-testid="key-rejected"
  >
    <KeyRejection :rejection="rejection" testid="key-rejected-chip" />
    <span class="text-muted-foreground"
      >ctxflow refused the key and the collector drops that data.</span
    >
  </div>
  <EmptyProject v-if="state === 'empty'" :keys-href="keysHref" />
  <WaitingForData
    v-else-if="state === 'waiting'"
    :caps="caps"
    @check="$emit('check')"
  />
  <slot v-else />
</template>
