<script setup lang="ts">
/** Shows the empty-project or waiting state instead of the view while the environment has no data. */
import { useClientNow } from "@/composables/useClientNow";
import type { useViewLoading } from "@/composables/useViewLoading";
import { computed } from "vue";
import type { EnvironmentCapabilities } from "#shared/capabilities";
import EmptyProject from "@/components/views/EmptyProject.vue";
import KeyRejection from "@/components/views/KeyRejection.vue";
import ViewProgress from "@/components/views/ViewProgress.vue";
import WaitingLine from "@/components/views/WaitingLine.vue";
import { latestRejection } from "#shared/api-keys";
import type { ApiKeySummary } from "#shared/tenancy";

const props = defineProps<{
  /** `empty`: no key traffic; `waiting`: key created, no span yet; anything else renders the view. */
  state: string;
  caps: EnvironmentCapabilities;
  keysHref: string;
  /** Keys of the environment: a recent 401 is shown instead of only "waiting". */
  keys?: ApiKeySummary[];
  /** The loading state of the view: a slow read shows its progress card above the view (with Cancel). */
  loading?: ReturnType<typeof useViewLoading>;
  /** The page is an edge-to-edge workspace: the gate fills its height and pads its own empty and waiting states. */
  edge?: boolean;
}>();
defineEmits<{ check: [] }>();

// Only while there is no data: once data flows, an old 401 is not news. Older than an hour hides.
const now = useClientNow();
const rejection = computed(() =>
  props.state === "empty" || props.state === "waiting"
    ? latestRejection(props.keys ?? [], now.value ?? undefined)
    : null,
);
</script>

<template>
  <div
    :class="
      edge
        ? [
            'flex min-h-0 flex-1 flex-col',
            (state === 'empty' || state === 'waiting') && 'p-4',
          ]
        : 'contents'
    "
  >
    <div
      v-if="rejection"
      class="mb-4 rounded-lg border border-border bg-card px-4 py-3 text-sm"
      data-testid="key-rejected"
    >
      <KeyRejection :rejection="rejection" testid="key-rejected-chip" />
    </div>
    <EmptyProject v-if="state === 'empty'" :keys-href="keysHref" />
    <WaitingLine
      v-else-if="state === 'waiting'"
      :caps="caps"
      @check="$emit('check')"
    />
    <template v-else>
      <ViewProgress
        v-if="loading"
        :class="edge && 'm-4'"
        :card="loading.progressCard.value"
        @cancel="loading.cancel()"
      />
      <slot />
    </template>
  </div>
</template>
