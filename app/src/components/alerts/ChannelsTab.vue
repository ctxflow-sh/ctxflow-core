<script setup lang="ts">
/** Where the rules of the project send their notices: list, add, test, change and delete. */
import { Plus } from "@lucide/vue";
import { useMutation, useQueryClient } from "@tanstack/vue-query";
import { computed, ref } from "vue";
import { useRoute } from "vue-router";
import ChannelDialog from "@/components/alerts/ChannelDialog.vue";
import ChannelRow from "@/components/alerts/ChannelRow.vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import QueryState from "@/components/app/QueryState.vue";
import RowsSkeleton from "@/components/app/RowsSkeleton.vue";
import SecretOnce from "@/components/app/SecretOnce.vue";
import { Button } from "@/components/ui/button";
import { invalidateOperations } from "@/composables/useAlertActions";
import { useAlertChannels } from "@/composables/useAlertData";
import {
  deleteAlertChannelMutation,
  rotateAlertChannelSecretMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import type {
  AlertsChannelBody as Channel,
  AlertsChannelSecretBody as ChannelSecret,
  AlertsRuleBody as Rule,
} from "@/generated/api/types.gen";
import { errorMessage } from "@/lib/errors";
import { plural } from "@/lib/format";
import { showNotice } from "@/lib/notice";

const props = defineProps<{
  projectId: string;
  /** The rules of the project, every environment: to say how many use a channel. */
  rules: Rule[];
  canConfigure: boolean;
  now: number | null;
}>();

const route = useRoute();
const queryClient = useQueryClient();
const channels = useAlertChannels(props.projectId);

const usedBy = (id: string): number =>
  props.rules.filter((r) => r.channelIds.includes(id)).length;

/** Reads again the channels, and the rules that name them. */
const refresh = (): Promise<void> =>
  invalidateOperations(queryClient, [
    "listAlertChannels",
    "listAlertRules",
    "getAlertRule",
  ]);

async function done(title: string): Promise<void> {
  await refresh();
  showNotice({ testid: "alert-channel-notice", title }, route.path);
}

/** The secret just made, shown until Done. */
const secret = ref<{ name: string; value: string; added: boolean } | null>(
  null,
);
function showSecret(channel: ChannelSecret, added: boolean): void {
  if (channel.signingSecret !== undefined)
    secret.value = {
      name: channel.name,
      value: channel.signingSecret,
      added,
    };
}

const dialogOpen = ref(false);
const editing = ref<Channel | null>(null);
function openDialog(channel: Channel | null): void {
  editing.value = channel;
  dialogOpen.value = true;
}
async function saved(message: string): Promise<void> {
  // A new webhook says so in the block of its secret.
  if (secret.value?.added) await refresh();
  else await done(message);
}

const remove = useMutation(deleteAlertChannelMutation());
const rotate = useMutation(rotateAlertChannelSecretMutation());
const target = ref<{ channel: Channel; action: "delete" | "rotate" } | null>(
  null,
);
const failure = ref("");
function ask(channel: Channel, action: "delete" | "rotate"): void {
  failure.value = "";
  target.value = { channel, action };
}
const confirmOpen = computed({
  get: () => target.value !== null,
  set: (open) => {
    if (!open) target.value = null;
  },
});
const deleting = computed(() => target.value?.action === "delete");
const deleteText = computed(() => {
  const n = usedBy(target.value?.channel.id ?? "");
  const they = n === 1 ? "it stops" : "they stop";
  return `Used by ${plural(n, "rule")}; ${they} sending here. The rules keep running and keep their other channels.`;
});

async function confirm(): Promise<void> {
  const t = target.value;
  if (t === null) return;
  failure.value = "";
  const path = { projectId: props.projectId, channelId: t.channel.id };
  try {
    if (t.action === "delete") {
      await remove.mutateAsync({ path });
      target.value = null;
      await done(`“${t.channel.name}” is deleted`);
    } else {
      const rotated = await rotate.mutateAsync({ path });
      target.value = null;
      showSecret(rotated, false);
      await refresh();
    }
  } catch (e) {
    failure.value = errorMessage(
      e,
      t.action === "delete"
        ? "Could not delete the channel."
        : "Could not rotate the secret.",
    );
  }
}
</script>

<template>
  <section aria-label="Channels">
    <div
      class="flex flex-wrap items-center justify-between gap-2 border-b border-border px-3.5 py-2"
    >
      <p class="min-w-0 flex-1 basis-64 text-sm text-muted-foreground">
        Where the rules of this project send their notices. A Slack or webhook
        address is encrypted and is never shown again. Every environment of the
        project can use them.
      </p>
      <Button
        v-if="canConfigure"
        size="sm"
        data-testid="alert-channel-new"
        @click="openDialog(null)"
        ><Plus />Add channel</Button
      >
    </div>

    <div
      v-if="secret"
      class="flex flex-col gap-2 border-b border-success bg-success/15 px-3.5 py-3"
      data-testid="alert-channel-secret"
    >
      <p role="status" class="text-sm font-semibold">
        {{
          secret.added
            ? `“${secret.name}” added`
            : `New secret for “${secret.name}”`
        }}
      </p>
      <p class="text-[13px] text-muted-foreground">
        This is its signing secret. Your receiver uses it to check the signature
        of each call.
      </p>
      <SecretOnce
        :secret="secret.value"
        testid="alert-channel-secret-value"
        copy-testid="alert-channel-secret-copy"
        label="Copy the signing secret"
      />
      <div>
        <Button
          size="sm"
          variant="outline"
          data-testid="alert-channel-secret-done"
          @click="secret = null"
          >Done</Button
        >
      </div>
    </div>

    <QueryState
      :pending="channels.isPending.value"
      :error="channels.error.value"
      @retry="channels.refetch()"
    >
      <template #loading>
        <RowsSkeleton :rows="2" height="h-12" />
      </template>
      <p
        v-if="channels.data.value?.length === 0"
        class="border-b border-border px-3.5 py-6 text-sm text-muted-foreground"
        data-testid="alert-channels-empty"
      >
        No channel yet.<template v-if="canConfigure">
          Add one so that a firing rule reaches you by email, Slack or
          webhook.</template
        >
      </p>
      <ul v-else class="divide-y divide-border border-b border-border">
        <ChannelRow
          v-for="c in channels.data.value"
          :key="c.id"
          :project-id="projectId"
          :channel="c"
          :used-by="usedBy(c.id)"
          :can-configure="canConfigure"
          :now="now"
          @edit="openDialog(c)"
          @rotate="ask(c, 'rotate')"
          @delete="ask(c, 'delete')"
        />
      </ul>
    </QueryState>

    <ChannelDialog
      v-model:open="dialogOpen"
      :project-id="projectId"
      :channel="editing"
      @saved="saved"
      @secret="(added) => showSecret(added, true)"
    />

    <ConfirmDialog
      v-model:open="confirmOpen"
      :title="
        deleting
          ? `Delete “${target?.channel.name ?? ''}”?`
          : `Rotate the secret of “${target?.channel.name ?? ''}”?`
      "
      :description="
        deleting
          ? deleteText
          : 'The old secret stops working now. Calls signed after this use the new one, which is shown once.'
      "
      :confirm-label="deleting ? 'Delete channel' : 'Rotate secret'"
      :loading="remove.isPending.value || rotate.isPending.value"
      @confirm="confirm"
    >
      <p v-if="failure" role="alert" class="text-destructive">{{ failure }}</p>
    </ConfirmDialog>
  </section>
</template>
