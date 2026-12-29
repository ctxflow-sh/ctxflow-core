<script setup lang="ts">
/**
 * API keys of one environment on the project page: the same states as the Keys section of the settings (in use, never
 * used, rejected, replaced and still in use, revoked), create (secret shown once), revoke of a
 * replaced key, and a link to that section, where keys are rotated.
 */
import { computed, ref } from "vue";
import { RouterLink } from "vue-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import CredentialDialogs from "@/components/app/CredentialDialogs.vue";
import KeyRows from "@/components/app/KeyRows.vue";
import KeySetup from "@/components/app/KeySetup.vue";
import { useCredentialFlow } from "@/composables/useCredentialFlow";
import { useOrgRole } from "@/composables/useOrgRole";
import { environmentKeysPath, environmentPath } from "@/lib/nav";
import {
  createApiKeyMutation,
  listApiKeysOptions,
  revokeApiKeyMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import { operationKey } from "@/lib/api-client";
import type { EnvkeysKeyBody as ApiKeySummary } from "@/generated/api/types.gen";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  /** Slug of the environment, used in test ids. */
  slug: string;
  /** Name of the environment, said in the create dialog. */
  environmentName?: string;
  /** Inside the keys section of the project page: no own title, the tab names the environment. */
  embedded?: boolean;
}>();
const emit = defineEmits<{ changed: [] }>();

const { can } = useOrgRole();
const queryClient = useQueryClient();
const keysQuery = useQuery(
  computed(() =>
    listApiKeysOptions({
      path: { projectId: props.projectId, environmentId: props.environmentId },
    }),
  ),
);
const keys = keysQuery.data;

const name = ref("");

const createKey = useMutation(createApiKeyMutation());
const revokeKey = useMutation(revokeApiKeyMutation());

/** Reads the keys again; the project page reloads its environments (key counts) through `changed`. */
async function reload(): Promise<void> {
  await queryClient.invalidateQueries({
    queryKey: operationKey("listApiKeys"),
  });
  emit("changed");
}

const { createOpen, pending, secret, revokeTarget, create, revoke } =
  useCredentialFlow("API key", reload);

async function createNamed(): Promise<void> {
  if (name.value.trim() === "") return;
  const created = await create(async () => {
    const key = await createKey.mutateAsync({
      path: {
        projectId: props.projectId,
        environmentId: props.environmentId,
      },
      body: { name: name.value },
    });
    createKey.reset();
    return key;
  });
  if (created) name.value = "";
}

function revokeConfirmed(): Promise<void> {
  return revoke((target) =>
    revokeKey.mutateAsync({
      path: {
        projectId: props.projectId,
        environmentId: props.environmentId,
        keyId: target.id,
      },
    }),
  );
}
</script>

<template>
  <div class="flex flex-col" :data-testid="`keys-${slug}`">
    <div class="flex items-center gap-3 border-b border-border px-3.5 py-2">
      <h3 v-if="!embedded" class="text-sm font-medium">API keys</h3>
      <RouterLink
        :to="environmentKeysPath(projectId, environmentId)"
        class="ml-auto text-sm text-primary underline-offset-4 hover:underline"
        :data-testid="`keys-manage-${slug}`"
        >Manage keys</RouterLink
      >
      <Button
        v-if="can({ apiKey: ['create'] })"
        size="sm"
        :data-testid="`key-create-${slug}`"
        @click="createOpen = true"
      >
        Create key
      </Button>
    </div>

    <KeyRows
      :keys="keys ?? []"
      :can-rotate="false"
      :can-revoke="can({ apiKey: ['revoke'] })"
      :empty-text="
        environmentName
          ? `No keys in ${environmentName} yet. Create one to send traces here.`
          : undefined
      "
      :data-testid="`key-list-${slug}`"
      @revoke="
        (k: ApiKeySummary) => (revokeTarget = { id: k.id, name: k.name })
      "
    />

    <CredentialDialogs
      v-model:create-open="createOpen"
      :pending="pending"
      :create-title="
        environmentName
          ? `Create API key in ${environmentName}`
          : 'Create API key'
      "
      create-description="The key sends data to this environment and downloads its live prompts, nothing else."
      :create-disabled="name.trim() === ''"
      :create-testid="`key-submit-${slug}`"
      :secret="secret"
      secret-title="Copy your API key"
      :secret-done-testid="`key-done-${slug}`"
      :revoke-name="revokeTarget?.name ?? null"
      revoke-description="Services that use this key stop sending data and downloading prompts at once. This cannot be undone."
      :revoke-testid="`key-revoke-confirm-${slug}`"
      @create="createNamed"
      @done="secret = null"
      @revoke="revokeConfirmed"
      @cancel-revoke="revokeTarget = null"
    >
      <template #fields>
        <div class="flex flex-col gap-1.75">
          <Label :for="`key-name-${slug}`">Name</Label>
          <Input
            :id="`key-name-${slug}`"
            v-model="name"
            placeholder="backend"
            :data-testid="`key-name-${slug}`"
            :disabled="pending"
          />
        </div>
      </template>
      <template #secret="{ secret: value }">
        <KeySetup :secret="value" :slug="slug" />
      </template>
      <template #secret-actions>
        <Button as-child variant="outline">
          <RouterLink
            :to="environmentPath(projectId, environmentId)"
            :data-testid="`key-open-${slug}`"
            @click="secret = null"
            >Open this environment</RouterLink
          >
        </Button>
      </template>
    </CredentialDialogs>
  </div>
</template>
