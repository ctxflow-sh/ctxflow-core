<!-- SPDX-License-Identifier: LicenseRef-ctxflow-SUL -->
<script setup lang="ts">
/**
 * The OIDC connection of the organization. The client secret is typed and sent, and never comes back: an empty field
 * keeps the stored one.
 */
import { useMutation, useQueryClient } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import CopyId from "@/components/app/CopyId.vue";
import SuccessNotice from "@/components/app/SuccessNotice.vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import SettingsRow from "@/components/views/SettingsRow.vue";
import SettingsSection from "@/components/views/SettingsSection.vue";
import { ssoErrorMessage } from "@/lib/ee/sso-errors";
import { errorEnvelopeCode } from "@/lib/errors";
import {
  deleteSsoConnectionMutation,
  getSsoSettingsQueryKey,
  putSsoConnectionMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import type { SsoConnectionBody } from "@/generated/api/types.gen";

const props = defineProps<{
  connection: SsoConnectionBody | null;
  /** The callback URL to register in the identity provider. */
  redirectUri: string;
  canConfigure: boolean;
}>();

const queryClient = useQueryClient();
const reload = () =>
  queryClient.invalidateQueries({ queryKey: getSsoSettingsQueryKey() });

const issuer = ref("");
const clientId = ref("");
const clientSecret = ref("");
const defaultRole = ref<SsoConnectionBody["defaultRole"]>("member");
const enabled = ref(false);
watch(
  () => props.connection,
  (connection) => {
    issuer.value = connection?.issuer ?? "";
    clientId.value = connection?.clientId ?? "";
    clientSecret.value = "";
    defaultRole.value = connection?.defaultRole ?? "member";
    enabled.value = connection?.enabled ?? false;
  },
  { immediate: true },
);

const put = useMutation(putSsoConnectionMutation());
const remove = useMutation(deleteSsoConnectionMutation());
const saving = computed(() => put.isPending.value);
const locked = computed(() => saving.value || !props.canConfigure);
/** A URL without surrounding spaces and final slashes. */
function bare(url: string): string {
  let text = url.trim();
  while (text.endsWith("/")) text = text.slice(0, -1);
  return text;
}
/** The stored secret is kept only for the issuer and client id it was saved with (a final slash aside). */
const secretRequired = computed(() => {
  const stored = props.connection;
  return (
    stored === null ||
    bare(issuer.value) !== bare(stored.issuer) ||
    clientId.value.trim() !== stored.clientId
  );
});
const incomplete = computed(
  () =>
    issuer.value.trim() === "" ||
    clientId.value.trim() === "" ||
    (secretRequired.value && clientSecret.value === ""),
);

const saved = ref(false);
const failure = ref<{ onIssuer: boolean; text: string } | null>(null);
/** An edit makes the result of the last save stale. */
function edited(): void {
  saved.value = false;
  failure.value = null;
}

async function save(): Promise<void> {
  if (locked.value || incomplete.value) return;
  edited();
  try {
    await put.mutateAsync({
      body: {
        issuer: issuer.value.trim(),
        clientId: clientId.value.trim(),
        defaultRole: defaultRole.value,
        enabled: enabled.value,
        ...(clientSecret.value === ""
          ? {}
          : { clientSecret: clientSecret.value }),
      },
    });
    await reload();
    clientSecret.value = "";
    saved.value = true;
  } catch (e) {
    failure.value = {
      onIssuer: errorEnvelopeCode(e) === "SSO_DISCOVERY_FAILED",
      text: ssoErrorMessage(e, "Could not save the connection."),
    };
  }
}

const removeOpen = ref(false);
const removeError = ref("");
/** The button of a removed connection is gone, so it cannot take the focus back: the issuer field does. */
const removed = ref(false);
function askRemove(): void {
  edited();
  removed.value = false;
  removeError.value = "";
  removeOpen.value = true;
}
async function confirmRemove(): Promise<void> {
  removeError.value = "";
  try {
    await remove.mutateAsync({});
    removed.value = true;
    removeOpen.value = false;
  } catch (e) {
    removeError.value = ssoErrorMessage(e, "Could not remove the connection.");
  }
  await reload();
}

const issuerInput = ref<InstanceType<typeof Input> | null>(null);
function restoreFocus(event: Event): void {
  const el: unknown = issuerInput.value?.$el;
  if (!removed.value || !(el instanceof HTMLElement)) return;
  event.preventDefault();
  el.focus();
}
</script>

<template>
  <SettingsSection title="Identity provider (OIDC)">
    <form novalidate @submit.prevent="save" @input="edited">
      <SettingsRow
        label="Redirect URI"
        description="Register this URI in your provider's app."
      >
        <div
          class="[&_code]:[overflow-wrap:anywhere]"
          data-testid="sso-redirect-uri"
        >
          <CopyId
            :value="redirectUri"
            label="redirect URI"
            testid="sso-redirect-uri"
          />
        </div>
      </SettingsRow>
      <SettingsRow label="Issuer URL" for="sso-issuer">
        <div class="flex flex-col gap-1.5">
          <Input
            id="sso-issuer"
            ref="issuerInput"
            v-model="issuer"
            size="sm"
            type="url"
            class="font-mono"
            autocomplete="off"
            spellcheck="false"
            :disabled="locked"
            :aria-invalid="failure?.onIssuer === true"
            :aria-describedby="
              failure?.onIssuer ? 'sso-issuer-error' : undefined
            "
            data-testid="sso-issuer"
          />
          <p
            v-if="failure?.onIssuer"
            id="sso-issuer-error"
            role="alert"
            class="text-sm text-destructive"
            data-testid="sso-error"
          >
            {{ failure.text }}
          </p>
        </div>
      </SettingsRow>
      <SettingsRow label="Client ID" for="sso-client-id">
        <Input
          id="sso-client-id"
          v-model="clientId"
          size="sm"
          class="font-mono"
          autocomplete="off"
          spellcheck="false"
          :disabled="locked"
          data-testid="sso-client-id"
        />
      </SettingsRow>
      <SettingsRow
        label="Client secret"
        :description="secretRequired ? undefined : 'Leave empty to keep it'"
        for="sso-client-secret"
      >
        <Input
          id="sso-client-secret"
          v-model="clientSecret"
          size="sm"
          type="password"
          class="font-mono"
          autocomplete="new-password"
          spellcheck="false"
          :required="secretRequired"
          :placeholder="
            connection?.clientSecretLast4
              ? `ends in ${connection.clientSecretLast4}`
              : undefined
          "
          :disabled="locked"
          data-testid="sso-client-secret"
        />
      </SettingsRow>
      <SettingsRow label="Role for new members" for="sso-default-role">
        <Select
          v-model="defaultRole"
          :disabled="locked"
          @update:model-value="edited"
        >
          <SelectTrigger
            id="sso-default-role"
            size="sm"
            class="w-40"
            data-testid="sso-default-role"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="member">Member</SelectItem>
            <SelectItem value="viewer">Viewer</SelectItem>
          </SelectContent>
        </Select>
      </SettingsRow>
      <SettingsRow label="Sign-in with SSO" for="sso-enabled">
        <Switch
          id="sso-enabled"
          v-model="enabled"
          :disabled="locked"
          data-testid="sso-enabled"
          @update:model-value="edited"
        />
      </SettingsRow>

      <div v-if="saved" class="px-3.5 pt-3 [&>*]:mb-0">
        <SuccessNotice
          variant="block"
          title="Connection saved"
          testid="sso-saved"
        />
      </div>
      <p
        v-if="failure && !failure.onIssuer"
        role="alert"
        class="px-3.5 pt-3 text-sm text-destructive"
        data-testid="sso-error"
      >
        {{ failure.text }}
      </p>
      <div
        v-if="canConfigure"
        class="flex flex-wrap justify-end gap-2 px-3.5 py-3"
      >
        <Button
          v-if="connection !== null"
          type="button"
          variant="outline"
          size="sm"
          :disabled="saving"
          data-testid="sso-remove"
          @click="askRemove"
          >Remove connection</Button
        >
        <Button
          type="submit"
          size="sm"
          :disabled="saving || incomplete"
          data-testid="sso-save"
          >Save connection</Button
        >
      </div>
    </form>

    <ConfirmDialog
      v-model:open="removeOpen"
      title="Remove the connection?"
      description="The identity provider settings and the client secret are deleted. Verified domains stay."
      confirm-label="Remove"
      :loading="remove.isPending.value"
      testid="sso-connection-delete"
      @confirm="confirmRemove"
      @close-auto-focus="restoreFocus"
    >
      <p v-if="removeError" role="alert" class="text-destructive">
        {{ removeError }}
      </p>
    </ConfirmDialog>
  </SettingsSection>
</template>
