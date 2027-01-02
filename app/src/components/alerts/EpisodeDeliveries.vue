<script setup lang="ts">
/** How each channel got the last message of an episode. */
import type {
  AlertsChannelBody as Channel,
  AlertsEpisodeBody as Episode,
  AlertsDeliveryBody as Delivery,
} from "@/generated/api/types.gen";
import { CHANNEL_TYPE_LABEL, isSending, SKIPPED_DELIVERY } from "@/lib/alerts";
import { plural } from "@/lib/format";

const props = defineProps<{ episode: Episode; channels: Channel[] }>();

/** The channel as History names it: "Slack Ops alerts", "Email to 3 members". */
function channelText(d: Delivery): string {
  if (d.channelType !== "email")
    return `${CHANNEL_TYPE_LABEL[d.channelType]} ${d.channelName}`;
  const to = props.channels.find((c) => c.id === d.channelId);
  return to ? `Email to ${plural(to.recipients.length, "member")}` : "Email";
}

function outcome(d: Delivery): { word: string; tone: string; why: string } {
  const why =
    d.httpStatus === null ? d.reason : `${d.httpStatus}, ${d.reason}`.trim();
  if (d.status === "sent")
    return { word: "delivered", tone: "text-success", why: "" };
  if (d.status === "failed")
    return { word: "failed", tone: "text-destructive", why };
  if (d.status === "superseded")
    return { word: SKIPPED_DELIVERY, tone: "text-muted-foreground", why: "" };
  if (isSending(d))
    return { word: "sending", tone: "text-muted-foreground", why: "" };
  return d.attempts > 0
    ? { word: "retrying", tone: "text-warning", why }
    : { word: "pending", tone: "text-muted-foreground", why: "" };
}
</script>

<template>
  <span
    v-if="episode.deliveries.length === 0"
    class="text-[13px] text-muted-foreground"
  >
    {{ episode.silenced ? "None: the rule was silenced" : "None" }}
  </span>
  <ul v-else class="flex flex-col gap-0.5 text-[13px]">
    <li
      v-for="d in episode.deliveries"
      :key="d.channelId"
      :data-testid="`alert-episode-delivery-${d.channelId}`"
      :data-status="d.status"
    >
      <span :class="['mr-1.5 font-mono text-xs', outcome(d).tone]">{{
        outcome(d).word
      }}</span>
      <span :title="d.at">{{ channelText(d) }}</span><span
        v-if="outcome(d).why"
        class="text-muted-foreground"
        >, {{ outcome(d).why }}</span
      >
    </li>
  </ul>
</template>
