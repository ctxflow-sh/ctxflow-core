<script setup lang="ts">
/**
 * Keys of an environment (M9): one row per key with its state, Create key, and Rotate (create the
 * new key → copy it once → revoke the old one now or later). After "Later" the old key stays
 * "replaced, still in use" until the user revokes it: there is no automatic revoke.
 */
import { Plus } from "@lucide/vue";
import { useMutation } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { toast } from "vue-sonner";
import { useClientNow } from "@/composables/useClientNow";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useOrgRole } from "@/composables/useOrgRole";
import CopyId from "@/components/app/CopyId.vue";
import CredentialDialogs from "@/components/app/CredentialDialogs.vue";
import KeyRows from "@/components/app/KeyRows.vue";
import KeySetup from "@/components/app/KeySetup.vue";
import SecretOnce from "@/components/app/SecretOnce.vue";
import AlertLine from "@/components/views/AlertLine.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import Toolbar from "@/components/views/Toolbar.vue";
import EdgePage from "@/components/app/EdgePage.vue";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { pendingRejection } from "#shared/api-keys";
import type { ApiKeySummary, CreatedApiKey } from "#shared/tenancy";
import { errorMessage } from "@/lib/errors";
import { orpc } from "@/lib/orpc";
import { otlpEndpoint } from "@/lib/otlp";
import ViewHeader from "@/components/views/ViewHeader.vue";

const env = useEnvironmentView();
useTitle(() => `Keys · ${env.environmentName.value} · ctxflow`);

const { can } = useOrgRole();
const route = useRoute();
const router = useRouter();
const endpoint = otlpEndpoint(location.origin);
const slug = computed(() => env.environment.value?.slug ?? "");
const keyParams = {
  projectId: env.projectId,
  environmentId: env.environmentId,
};
// A created secret comes back once: it lives only in the refs of this page, cleared when its dialog closes.
const createKey = useMutation(
  orpc.projectEnvironments.apiKeys.create.mutationOptions(),
);
const rotateKey = useMutation(
  orpc.projectEnvironments.apiKeys.rotate.mutationOptions(),
);
const revokeKey = useMutation(
  orpc.projectEnvironments.apiKeys.revoke.mutationOptions(),
);
const keys = computed(() => env.keys.value);
const now = useClientNow();

/** The key whose latest 401 is still pending (the one alert of the page). */
const rejected = computed(() => {
  let found: { key: ApiKeySummary; at: number } | null = null;
  for (const key of keys.value) {
    const r = pendingRejection(key, now.value ?? undefined);
    if (r !== null && (found === null || Date.parse(r.at) > found.at))
      found = { key, at: Date.parse(r.at) };
  }
  return found?.key ?? null;
});

const pending = ref(false);

/* Create: name → the secret once with the set-up (SDK first). */
const createOpen = ref(false);
const createName = ref("");
/** Secret of the key just created. Lives only in this ref; never persisted. */
const createdSecret = ref<string | null>(null);
// The alert's action opens the dialog through the URL (`?create`).
watch(
  () => route.query.create,
  (v) => {
    if (v === undefined) return;
    createOpen.value = true;
    void router.push({ query: { ...route.query, create: undefined } });
  },
  { immediate: true },
);

async function create(): Promise<void> {
  if (createName.value.trim() === "" || pending.value) return;
  pending.value = true;
  try {
    const created = await createKey.mutateAsync({
      ...keyParams,
      name: createName.value,
    });
    createdSecret.value = created.secret;
    createKey.reset();
    createOpen.value = false;
    createName.value = "";
    await env.recheck();
  } catch (e) {
    toast.error(errorMessage(e, "Could not create the API key."));
  } finally {
    pending.value = false;
  }
}

/* Rotate: name of the new key → copy it once → revoke the old one now or later. */
const rotating = ref<ApiKeySummary | null>(null);
const rotateName = ref("");
const rotated = ref<CreatedApiKey | null>(null);

function startRotate(key: ApiKeySummary): void {
  rotating.value = key;
  rotateName.value = `${key.name}-2`.slice(0, 80);
  rotated.value = null;
}

function closeRotate(): void {
  rotating.value = null;
  rotated.value = null;
}

async function rotate(): Promise<void> {
  const old = rotating.value;
  if (old === null || rotateName.value.trim() === "" || pending.value) return;
  pending.value = true;
  try {
    const created = await rotateKey.mutateAsync({
      ...keyParams,
      keyId: old.id,
      name: rotateName.value,
    });
    rotated.value = created;
    rotateKey.reset();
    await env.recheck();
  } catch (e) {
    toast.error(errorMessage(e, "Could not rotate the API key."));
  } finally {
    pending.value = false;
  }
}

/* Revoke: a replaced key from its row, or the old key at the end of a rotation. */
const revokeTarget = ref<ApiKeySummary | null>(null);

async function revoke(key: ApiKeySummary): Promise<boolean> {
  if (pending.value) return false;
  pending.value = true;
  try {
    await revokeKey.mutateAsync({ ...keyParams, keyId: key.id });
    await env.recheck();
    return true;
  } catch (e) {
    toast.error(errorMessage(e, "Could not revoke the API key."));
    return false;
  } finally {
    pending.value = false;
  }
}

async function revokeOldNow(): Promise<void> {
  const old = rotating.value;
  if (old !== null && (await revoke(old))) closeRotate();
}

async function revokeConfirmed(): Promise<void> {
  const target = revokeTarget.value;
  if (target !== null && (await revoke(target))) revokeTarget.value = null;
}
</script>

<template>
  <EnvironmentBoundary :env="env">
    <EdgePage>
      <ViewHeader title="Keys" />
      <Toolbar>
        <template #leading>
          <p
            class="flex items-center gap-2 text-sm text-muted-foreground"
            data-testid="keys-endpoint"
          >
            Endpoint
            <CopyId :value="endpoint" label="endpoint" testid="endpoint" />
          </p>
        </template>
        <template #trailing>
          <Button
            v-if="can({ apiKey: ['create'] })"
            size="sm"
            data-testid="key-create"
            @click="createOpen = true"
            ><Plus />Create key</Button
          >
        </template>
      </Toolbar>
      <div v-if="rejected" class="border-b border-border px-3.5 py-2">
        <AlertLine
          tone="failed"
          :action="
            can({ apiKey: ['create'] })
              ? { label: 'Create key', to: { query: { create: '1' } } }
              : undefined
          "
        >
          <template v-if="rejected.revokedAt !== null">
            The collector still sends
            <strong class="font-medium">{{ rejected.name }}</strong>, which is
            revoked.
          </template>
          <template v-else>
            The collector sends
            <strong class="font-medium">{{ rejected.name }}</strong> with a
            wrong secret.
          </template>
        </AlertLine>
      </div>
      <Panel scroll>
        <template #header
          ><PanelHeader title="Keys" :count="keys.length"
        /></template>
        <KeyRows
          :keys="keys"
          :can-rotate="can({ apiKey: ['create'] })"
          :can-revoke="can({ apiKey: ['revoke'] })"
          @rotate="startRotate"
          @revoke="(k: ApiKeySummary) => (revokeTarget = k)"
        />
      </Panel>

      <CredentialDialogs
        v-model:create-open="createOpen"
        :pending="pending"
        create-title="Create key"
        create-description="The key sends data to this environment only."
        :create-disabled="createName.trim() === ''"
        create-testid="key-create-submit"
        :secret="createdSecret"
        secret-title="Copy your API key"
        secret-done-testid="key-done"
        :revoke-name="revokeTarget?.name ?? null"
        revoke-description="Services that still use it stop sending data at once."
        revoke-testid="key-revoke-confirm"
        @create="create"
        @done="createdSecret = null"
        @revoke="revokeConfirmed"
        @cancel-revoke="revokeTarget = null"
      >
        <template #fields>
          <div class="flex flex-col gap-2">
            <Label for="key-create-name">Name</Label>
            <Input
              id="key-create-name"
              v-model="createName"
              placeholder="collector-prod"
              data-testid="key-create-name"
              :disabled="pending"
            />
          </div>
        </template>
        <template #secret="{ secret: value }">
          <KeySetup :secret="value" :slug="slug" />
        </template>
      </CredentialDialogs>

      <Dialog
        :open="rotating !== null"
        @update:open="(o: boolean) => !o && rotated === null && closeRotate()"
      >
        <DialogContent
          class="sm:max-w-lg"
          :show-close-button="rotated === null"
          data-testid="rotate-dialog"
          @escape-key-down="
            (e: KeyboardEvent) => rotated !== null && e.preventDefault()
          "
          @interact-outside="
            (e: Event) => rotated !== null && e.preventDefault()
          "
        >
          <form
            v-if="rotated === null"
            class="flex flex-col gap-4"
            @submit.prevent="rotate"
          >
            <DialogHeader>
              <DialogTitle>Rotate {{ rotating?.name }}</DialogTitle>
              <DialogDescription>
                The old key keeps working until you revoke it.
              </DialogDescription>
            </DialogHeader>
            <div class="flex flex-col gap-2">
              <Label for="rotate-name">New key name</Label>
              <Input
                id="rotate-name"
                v-model="rotateName"
                data-testid="rotate-name"
                :disabled="pending"
              />
            </div>
            <DialogFooter>
              <Button type="button" variant="ghost" @click="closeRotate"
                >Cancel</Button
              >
              <Button
                type="submit"
                data-testid="rotate-create"
                :disabled="pending || rotateName.trim() === ''"
                >Create new key</Button
              >
            </DialogFooter>
          </form>
          <template v-else>
            <DialogHeader>
              <DialogTitle>Copy {{ rotated.name }}</DialogTitle>
              <DialogDescription>
                Put it in the collector as
                <code class="font-mono text-xs">CTXFLOW_API_KEY</code>.
              </DialogDescription>
            </DialogHeader>
            <SecretOnce
              :secret="rotated.secret"
              testid="rotate-secret"
              copy-testid="rotate-copy"
            />
            <div
              class="flex flex-col gap-3 rounded-md border border-border p-3 sm:flex-row sm:items-center"
              data-testid="rotate-revoke"
            >
              <p class="flex-1 text-sm">
                Revoke
                <strong class="font-medium">{{ rotating?.name }}</strong>?
              </p>
              <div class="flex gap-2">
                <Button
                  variant="outline"
                  size="sm"
                  data-testid="rotate-later"
                  @click="closeRotate"
                  >Later</Button
                >
                <Button
                  v-if="can({ apiKey: ['revoke'] })"
                  variant="destructive"
                  size="sm"
                  data-testid="rotate-revoke-now"
                  :disabled="pending"
                  @click="revokeOldNow"
                  >Revoke now</Button
                >
              </div>
            </div>
          </template>
        </DialogContent>
      </Dialog>
    </EdgePage>
  </EnvironmentBoundary>
</template>
