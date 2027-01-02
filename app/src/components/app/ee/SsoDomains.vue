<!-- SPDX-License-Identifier: LicenseRef-ctxflow-SUL -->
<script setup lang="ts">
/** Email domains of the single sign-on: add one, show the DNS record of a pending one, check it and remove it. */
import { useMutation, useQueryClient } from "@tanstack/vue-query";
import { ref, watch } from "vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import CopyId from "@/components/app/CopyId.vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import SettingsSection from "@/components/views/SettingsSection.vue";
import { formatAgo } from "@/lib/api-keys";
import { ssoErrorMessage } from "@/lib/ee/sso-errors";
import {
  addSsoDomainMutation,
  deleteSsoDomainMutation,
  getSsoSettingsQueryKey,
  verifySsoDomainMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import type { SsoDomainBody } from "@/generated/api/types.gen";

defineProps<{
  domains: readonly SsoDomainBody[];
  now: number;
  canConfigure: boolean;
}>();

const queryClient = useQueryClient();
const reload = () =>
  queryClient.invalidateQueries({ queryKey: getSsoSettingsQueryKey() });

const add = useMutation(addSsoDomainMutation());
const verify = useMutation(verifySsoDomainMutation());
const remove = useMutation(deleteSsoDomainMutation());

/** The failure of the last action: of the add form (`domain` null) or of the row of one domain. */
const failure = ref<{ domain: string | null; text: string } | null>(null);

const draft = ref("");
watch(draft, () => {
  if (failure.value?.domain === null) failure.value = null;
});

async function addDomain(): Promise<void> {
  const domain = draft.value.trim();
  if (domain === "" || add.isPending.value) return;
  failure.value = null;
  try {
    await add.mutateAsync({ body: { domain } });
    draft.value = "";
  } catch (e) {
    failure.value = {
      domain: null,
      text: ssoErrorMessage(e, "Could not add the domain."),
    };
  }
  await reload();
}

const checking = ref<string | null>(null);
async function check(domain: string): Promise<void> {
  failure.value = null;
  checking.value = domain;
  try {
    await verify.mutateAsync({ path: { domain } });
  } catch (e) {
    failure.value = {
      domain,
      text: ssoErrorMessage(e, "Could not check the record."),
    };
  }
  await reload();
  checking.value = null;
}

const removeOpen = ref(false);
/** Kept after the dialog closes, so its title does not change while it fades out. */
const removeTarget = ref("");
const removeError = ref("");
/** The row of a removed domain is gone, so its button cannot take the focus back: the domain field does. */
const removed = ref(false);
function askRemove(domain: string): void {
  removed.value = false;
  removeError.value = "";
  removeTarget.value = domain;
  removeOpen.value = true;
}
async function confirmRemove(): Promise<void> {
  removeError.value = "";
  try {
    await remove.mutateAsync({ path: { domain: removeTarget.value } });
    removed.value = true;
    removeOpen.value = false;
  } catch (e) {
    removeError.value = ssoErrorMessage(e, "Could not remove the domain.");
  }
  await reload();
}

const input = ref<InstanceType<typeof Input> | null>(null);
function restoreFocus(event: Event): void {
  const el: unknown = input.value?.$el;
  if (!removed.value || !(el instanceof HTMLElement)) return;
  event.preventDefault();
  el.focus();
}
</script>

<template>
  <SettingsSection title="Domains" :count="domains.length">
    <ul v-if="domains.length > 0" class="divide-y divide-border border-b">
      <li
        v-for="d in domains"
        :key="d.domain"
        class="flex flex-col gap-2 px-3.5 py-3"
        :data-testid="`sso-domain-row-${d.domain}`"
      >
        <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
          <span class="text-sm font-medium [overflow-wrap:anywhere]">{{
            d.domain
          }}</span>
          <span
            class="text-xs"
            :class="
              d.status === 'verified' ? 'text-success' : 'text-muted-foreground'
            "
          >
            <template v-if="d.status === 'pending'"
              >Waiting for DNS record</template
            >
            <template v-else
              >Verified
              {{
                d.verifiedAt === null ? "" : formatAgo(d.verifiedAt, now)
              }}</template
            >
          </span>
          <Button
            v-if="canConfigure"
            variant="ghost"
            size="xs"
            class="ml-auto"
            :aria-label="`Remove ${d.domain}`"
            :data-testid="`sso-domain-remove-${d.domain}`"
            @click="askRemove(d.domain)"
            >Remove</Button
          >
        </div>
        <template v-if="d.status === 'pending'">
          <p class="text-[13px] text-muted-foreground">
            Add this TXT record at your DNS provider, then check it:
          </p>
          <dl
            class="grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3 text-[13px] [&_code]:[overflow-wrap:anywhere]"
          >
            <dt class="text-muted-foreground">Name</dt>
            <dd>
              <CopyId
                :value="d.txtName"
                label="record name"
                :testid="`sso-txt-name-${d.domain}`"
              />
            </dd>
            <dt class="text-muted-foreground">Value</dt>
            <dd>
              <CopyId
                :value="d.txtValue"
                label="record value"
                :testid="`sso-txt-value-${d.domain}`"
              />
            </dd>
          </dl>
          <div v-if="canConfigure">
            <Button
              variant="outline"
              size="sm"
              :disabled="checking !== null"
              :data-testid="`sso-domain-verify-${d.domain}`"
              @click="check(d.domain)"
              >Check record</Button
            >
          </div>
        </template>
        <p
          v-if="failure?.domain === d.domain"
          role="alert"
          class="text-sm text-destructive"
          data-testid="sso-error"
        >
          {{ failure.text }}
        </p>
      </li>
    </ul>

    <form
      v-if="canConfigure"
      class="flex flex-col gap-1.5 border-b border-border px-3.5 py-3"
      novalidate
      @submit.prevent="addDomain"
    >
      <div class="flex max-w-[520px] items-center gap-2">
        <Input
          ref="input"
          v-model="draft"
          size="sm"
          class="flex-1"
          aria-label="Domain"
          placeholder="example.com"
          autocomplete="off"
          spellcheck="false"
          :aria-invalid="failure?.domain === null"
          data-testid="sso-domain-input"
        />
        <Button
          type="submit"
          variant="outline"
          size="sm"
          :disabled="draft.trim() === '' || add.isPending.value"
          data-testid="sso-domain-add"
          >Add domain</Button
        >
      </div>
      <p
        v-if="failure?.domain === null"
        role="alert"
        class="text-sm text-destructive"
        data-testid="sso-error"
      >
        {{ failure.text }}
      </p>
    </form>

    <ConfirmDialog
      v-model:open="removeOpen"
      :title="`Remove ${removeTarget}?`"
      description="Members with an email at this domain can no longer use single sign-on. To add it again you have to verify it again."
      confirm-label="Remove"
      :loading="remove.isPending.value"
      testid="sso-domain-delete"
      @confirm="confirmRemove"
      @close-auto-focus="restoreFocus"
    >
      <p v-if="removeError" role="alert" class="text-destructive">
        {{ removeError }}
      </p>
    </ConfirmDialog>
  </SettingsSection>
</template>
