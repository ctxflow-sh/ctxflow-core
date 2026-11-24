<script setup lang="ts">
/** "Rejected 2 min ago · revoked": the last 401 of a key, with the fix behind an (i). */
import InfoPopover from "@/components/views/InfoPopover.vue";
import StatusChip from "@/components/views/StatusChip.vue";
import {
  REJECTION_HELP,
  REJECTION_LABEL,
  formatAgo,
  type KeyRejection,
} from "@/lib/api-keys";
import { formatDateTime } from "@/lib/format";

const props = defineProps<{
  /** Nothing is rendered for null. */
  rejection: KeyRejection | null;
  testid?: string;
}>();

// The clock starts on the client: the server render shows the absolute time, so both agree.
const now = ref<number | null>(null);
let timer: ReturnType<typeof setInterval> | undefined;
onMounted(() => {
  now.value = Date.now();
  timer = setInterval(() => (now.value = Date.now()), 30_000);
});
onBeforeUnmount(() => clearInterval(timer));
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
