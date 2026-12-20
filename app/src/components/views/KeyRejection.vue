<script setup lang="ts">
/** "Rejected 2 min ago · revoked": the last 401 of a key, with the fix behind an (i). */
import { useClientNow } from "@/composables/useClientNow";
import { computed } from "vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import StatusChip from "@/components/views/StatusChip.vue";
import type { KeyRejection } from "#shared/api-keys";
import {
  REJECTION_HELP,
  REJECTION_LABEL,
  formatAgo,
  type ApiKeyRejectionReason,
} from "@/lib/api-keys";
import { formatDateTime } from "@/lib/format";

const props = defineProps<{
  /** Nothing is rendered for null. */
  rejection: KeyRejection<ApiKeyRejectionReason> | null;
  testid?: string;
}>();

// No clock on the server: it renders the absolute time, so both renders agree.
const now = useClientNow();
const text = computed(() => {
  const r = props.rejection;
  if (r === null) return null;
  const when =
    now.value === null ? formatDateTime(r.at) : formatAgo(r.at, now.value);
  return `Rejected ${when} · ${REJECTION_LABEL[r.reason]}`;
});
</script>

<template>
  <span
    v-if="rejection !== null && text !== null"
    class="inline-flex items-center gap-1"
    :data-testid="testid"
  >
    <StatusChip kind="warning" :label="text" />
    <InfoPopover
      label="the rejection"
      :text="REJECTION_HELP[rejection.reason]"
      :testid="testid === undefined ? undefined : `${testid}-info`"
    />
  </span>
</template>
