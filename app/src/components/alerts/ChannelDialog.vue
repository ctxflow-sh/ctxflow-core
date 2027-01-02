<script setup lang="ts">
/** The form of a channel: to add one, or to change its name, recipients or address. */
import { useMutation } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
import FormDialog from "@/components/app/FormDialog.vue";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import SegmentedSwitch from "@/components/views/SegmentedSwitch.vue";
import { useDialogSubmit } from "@/composables/useDialogSubmit";
import { useFullOrganization } from "@/composables/useFullOrganization";
import {
  createAlertChannelMutation,
  updateAlertChannelMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import type {
  AlertsChannelBody as Channel,
  AlertsChannelSecretBody as ChannelSecret,
} from "@/generated/api/types.gen";
import { CHANNEL_TYPE_LABEL, type ChannelType } from "@/lib/alerts";

const props = defineProps<{
  projectId: string;
  /** The channel to change; null to add one. */
  channel: Channel | null;
}>();
const emit = defineEmits<{
  saved: [message: string];
  /** A webhook was added: its secret is shown once. */
  secret: [added: ChannelSecret];
}>();
const open = defineModel<boolean>("open", { required: true });

const TYPES: readonly ChannelType[] = ["email", "slack", "webhook"];
const URL_EXAMPLE: Readonly<Record<ChannelType, string>> = {
  email: "",
  slack: "https://hooks.slack.com/services/…",
  webhook: "https://example.com/hooks/ctxflow",
};

const name = ref("");
const channelType = ref<ChannelType>("slack");
const url = ref("");
const recipients = ref<string[]>([]);
const typed = () =>
  JSON.stringify([name.value, channelType.value, url.value, recipients.value]);
const initial = ref("");

const organization = useFullOrganization();
const members = computed(() => organization.data.value?.members ?? []);

const create = useMutation(createAlertChannelMutation());
const update = useMutation(updateAlertChannelMutation());
const saving = computed(() => create.isPending.value || update.isPending.value);

const incomplete = computed(() => {
  if (name.value.trim() === "") return true;
  if (channelType.value === "email") return recipients.value.length === 0;
  return props.channel === null && url.value.trim() === "";
});

/** Where the channel sends, as typed; an address left empty keeps the current one. */
function destinationOf() {
  if (channelType.value === "email") return { recipients: recipients.value };
  return url.value.trim() === "" ? {} : { url: url.value.trim() };
}

async function save(): Promise<string> {
  const target = props.channel;
  const destination = destinationOf();
  if (target !== null) {
    const saved = await update.mutateAsync({
      path: { projectId: props.projectId, channelId: target.id },
      body: { name: name.value.trim(), ...destination },
    });
    return `“${saved.name}” is saved`;
  }
  const added = await create.mutateAsync({
    path: { projectId: props.projectId },
    body: { name: name.value.trim(), type: channelType.value, ...destination },
  });
  if (added.signingSecret !== undefined) emit("secret", added);
  return `“${added.name}” is added`;
}

const { error, submit } = useDialogSubmit({
  open,
  blocked: () => saving.value || incomplete.value,
  save,
  saved: (message) => emit("saved", message),
  fallback: "Could not save the channel.",
});

watch(open, (isOpen) => {
  if (!isOpen) {
    url.value = "";
    create.reset();
    update.reset();
    return;
  }
  name.value = props.channel?.name ?? "";
  channelType.value = props.channel?.type ?? "slack";
  url.value = "";
  recipients.value = [...(props.channel?.recipients ?? [])];
  error.value = "";
  initial.value = typed();
});

const dirty = computed(() => typed() !== initial.value);

function toggle(id: string, on: boolean): void {
  recipients.value = on
    ? [...recipients.value, id]
    : recipients.value.filter((r) => r !== id);
}
</script>

<template>
  <FormDialog
    v-model:open="open"
    :title="channel === null ? 'Add a channel' : `Edit “${channel.name}”`"
    description="A Slack or webhook address is encrypted and is never shown again."
    :submit-label="channel === null ? 'Add channel' : 'Save'"
    :blocked="saving || incomplete"
    :error="error"
    testid="alert-channel"
    :dirty="dirty"
    :busy="saving"
    @submit="submit"
  >
    <div class="flex flex-col gap-1.75">
      <Label for="alert-channel-name">Name</Label>
      <Input
        id="alert-channel-name"
        v-model="name"
        maxlength="120"
        autocomplete="off"
        data-testid="alert-channel-name"
      />
    </div>
    <div class="flex flex-col items-start gap-1.75">
      <span class="text-sm font-medium">Type</span>
      <div data-testid="alert-channel-type" :data-value="channelType">
        <SegmentedSwitch
          :model-value="channelType"
          :options="TYPES.map((t) => ({ id: t, label: CHANNEL_TYPE_LABEL[t] }))"
          label="Type"
          testid="alert-channel-type"
          @update:model-value="channel === null && (channelType = $event)"
        />
      </div>
    </div>
    <fieldset
      v-if="channelType === 'email'"
      class="flex flex-col gap-2"
      data-testid="alert-channel-recipients"
    >
      <legend class="mb-2 text-sm font-medium">Recipients</legend>
      <p class="text-[13px] text-muted-foreground">
        Members with a verified email.
      </p>
      <div v-for="m in members" :key="m.userId" class="flex items-center gap-2">
        <Checkbox
          :id="`alert-recipient-${m.userId}`"
          :model-value="recipients.includes(m.userId)"
          @update:model-value="toggle(m.userId, $event === true)"
        />
        <Label :for="`alert-recipient-${m.userId}`" class="font-normal"
          >{{ m.user.name }}
          <span class="text-xs text-muted-foreground">{{
            m.user.email
          }}</span></Label
        >
      </div>
    </fieldset>
    <div v-else class="flex flex-col gap-1.75">
      <Label for="alert-channel-url">{{
        channelType === "slack" ? "Incoming webhook URL" : "URL"
      }}</Label>
      <Input
        id="alert-channel-url"
        v-model="url"
        type="url"
        autocomplete="off"
        spellcheck="false"
        class="font-mono"
        :placeholder="URL_EXAMPLE[channelType]"
        data-testid="alert-channel-url"
      />
      <p v-if="channel !== null" class="text-[13px] text-muted-foreground">
        Leave empty to keep the current address.
      </p>
    </div>
  </FormDialog>
</template>
