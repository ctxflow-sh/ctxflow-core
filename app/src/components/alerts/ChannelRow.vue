<script setup lang="ts">
/** One channel: where it sends, how its last message went, and the test with its result under the row. */
import { Loader2Icon } from "@lucide/vue";
import { useMutation } from "@tanstack/vue-query";
import { computed, watch } from "vue";
import TestResult from "@/components/app/TestResult.vue";
import { Button } from "@/components/ui/button";
import { testAlertChannelMutation } from "@/generated/api/@tanstack/vue-query.gen";
import type { AlertsChannelBody as Channel } from "@/generated/api/types.gen";
import {
  CHANNEL_TYPE_LABEL,
  formatAlertAgo,
  isSending,
  SKIPPED_DELIVERY,
} from "@/lib/alerts";
import { errorMessage } from "@/lib/errors";
import { plural } from "@/lib/format";

const props = defineProps<{
  projectId: string;
  channel: Channel;
  /** Rules that send to it. */
  usedBy: number;
  canConfigure: boolean;
  now: number | null;
}>();
defineEmits<{ edit: []; rotate: []; delete: [] }>();

const test = useMutation(testAlertChannelMutation());
function runTest(): void {
  test.mutate({
    path: { projectId: props.projectId, channelId: props.channel.id },
  });
}
// A result is about the channel as it was tested.
watch(
  () => props.channel.updatedAt,
  () => test.reset(),
);

const target = computed(() => {
  const { type, hint, recipients } = props.channel;
  return type === "email"
    ? `${plural(recipients.length, "member")} with a verified email`
    : `Address ${hint}`;
});

const last = computed(() => {
  const d = props.channel.lastDelivery;
  if (d === null) return { text: "Nothing sent yet", bad: false };
  const when = props.now === null ? "" : formatAlertAgo(d.at, props.now);
  const what = d.event === "test" ? "Test" : "Last message";
  if (d.status === "sent") return { text: `${what} sent ${when}`, bad: false };
  if (d.status === "superseded") return { text: SKIPPED_DELIVERY, bad: false };
  if (d.status === "pending") {
    const state = isSending(d) ? "sending" : "pending";
    return { text: `${what} ${state} ${when}`, bad: false };
  }
  const why = d.httpStatus === null ? d.reason : `${d.httpStatus} ${d.reason}`;
  return { text: `${what} failed ${when}: ${why}`, bad: true };
});

/** Who answered a test, by channel type. */
const ANSWERER: Record<Channel["type"], string> = {
  slack: "Slack",
  webhook: "The receiver",
  email: "The mail server",
};

const result = computed(() => {
  if (test.error.value)
    return {
      ok: false,
      text: errorMessage(test.error.value, "Could not send the test."),
    };
  const data = test.data.value;
  if (data === undefined) return null;
  const answered =
    data.httpStatus === null
      ? ""
      : `${ANSWERER[props.channel.type]} answered ${data.httpStatus}`;
  if (data.ok)
    return {
      ok: true,
      text: ["Test sent.", answered && `${answered}.`].join(" ").trim(),
    };
  return {
    ok: false,
    text: answered
      ? `Test failed. ${answered}: ${data.reason}.`
      : `Test failed: ${data.reason}.`,
  };
});
</script>

<template>
  <li
    class="flex flex-col gap-1.5 px-3.5 py-2.5"
    :data-testid="`alert-channel-row-${channel.id}`"
  >
    <div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
      <div class="min-w-0">
        <p class="truncate text-sm font-medium">{{ channel.name }}</p>
        <p
          class="flex flex-wrap items-center gap-x-3 gap-y-1 text-[13px] text-muted-foreground"
        >
          <span class="rounded-md border border-border px-1.5 py-px text-xs">{{
            CHANNEL_TYPE_LABEL[channel.type]
          }}</span>
          <span class="break-all">{{ target }}</span>
          <span>Used by {{ plural(usedBy, "rule") }}</span>
          <time
            v-if="channel.lastDelivery"
            :class="last.bad && 'text-destructive'"
            :datetime="channel.lastDelivery.at"
            :title="channel.lastDelivery.at"
            >{{ last.text }}</time
          >
          <span v-else>{{ last.text }}</span>
        </p>
        <p
          v-if="channel.secretState === 'needs_new_secret'"
          class="text-[13px] text-warning"
        >
          The stored address or secret cannot be read: enter the address again
          {{ channel.type === "webhook" ? "and rotate the secret" : "" }}.
        </p>
      </div>
      <div v-if="canConfigure" class="flex flex-wrap items-center gap-2">
        <Button
          variant="outline"
          size="sm"
          :disabled="test.isPending.value"
          :aria-label="`Send test to ${channel.name}`"
          data-testid="alert-channel-test"
          @click="runTest"
        >
          <Loader2Icon v-if="test.isPending.value" class="animate-spin" />
          Send test
        </Button>
        <Button
          v-if="channel.type === 'webhook'"
          variant="outline"
          size="sm"
          :aria-label="`Rotate the secret of ${channel.name}`"
          data-testid="alert-channel-rotate"
          @click="$emit('rotate')"
          >Rotate secret</Button
        >
        <Button
          variant="outline"
          size="sm"
          :aria-label="`Edit ${channel.name}`"
          data-testid="alert-channel-edit"
          @click="$emit('edit')"
          >Edit</Button
        >
        <Button
          variant="outline"
          size="sm"
          class="border-destructive/50 text-destructive"
          :aria-label="`Delete ${channel.name}`"
          data-testid="alert-channel-delete"
          @click="$emit('delete')"
          >Delete</Button
        >
      </div>
    </div>
    <TestResult :result="result" data-testid="alert-channel-test-result" />
  </li>
</template>
