<script setup lang="ts">
/**
 * API keys of one environment on the project page: the same states as the Keys view (in use, never
 * used, rejected, replaced and still in use, revoked), create (secret shown once), revoke of a
 * replaced key, and a link to the Keys view, where keys are rotated.
 */
import { computed, ref } from "vue";
import { RouterLink } from "vue-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { toast } from "vue-sonner";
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
import KeyRows from "@/components/app/KeyRows.vue";
import KeySetup from "@/components/app/KeySetup.vue";
import { useOrgRole } from "@/composables/useOrgRole";
import { errorMessage } from "@/lib/errors";
import { orpc } from "@/lib/orpc";
import { environmentPath } from "@/lib/nav";
import type { ApiKeySummary } from "#shared/tenancy";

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
    orpc.projectEnvironments.apiKeys.list.queryOptions({
      input: {
        projectId: props.projectId,
        environmentId: props.environmentId,
      },
    }),
  ),
);
const keys = keysQuery.data;

const createOpen = ref(false);
const name = ref("");
const pending = ref(false);
/** Full secret of the key just created. Lives only in this ref; never persisted. */
const secret = ref<string | null>(null);
const revokeTarget = ref<{ id: string; name: string } | null>(null);

const createKey = useMutation(
  orpc.projectEnvironments.apiKeys.create.mutationOptions(),
);
const revokeKey = useMutation(
  orpc.projectEnvironments.apiKeys.revoke.mutationOptions(),
);

/** Reads the keys again; the project page reloads its environments (key counts) through `changed`. */
async function reload(): Promise<void> {
  await queryClient.invalidateQueries({
    queryKey: orpc.projectEnvironments.apiKeys.list.key(),
  });
}

async function create(): Promise<void> {
  if (name.value.trim() === "" || pending.value) return;
  pending.value = true;
  try {
    const created = await createKey.mutateAsync({
      projectId: props.projectId,
      environmentId: props.environmentId,
      name: name.value,
    });
    secret.value = created.secret;
    createKey.reset();
    createOpen.value = false;
    name.value = "";
    await reload();
    emit("changed");
  } catch (e) {
    toast.error(errorMessage(e, "Could not create the API key."));
  } finally {
    pending.value = false;
  }
}

async function revoke(): Promise<void> {
  const target = revokeTarget.value;
  if (target === null || pending.value) return;
  pending.value = true;
  try {
    await revokeKey.mutateAsync({
      projectId: props.projectId,
      environmentId: props.environmentId,
      keyId: target.id,
    });
    revokeTarget.value = null;
    await reload();
    emit("changed");
  } catch (e) {
    toast.error(errorMessage(e, "Could not revoke the API key."));
  } finally {
    pending.value = false;
  }
}
</script>

<template>
  <div class="flex flex-col gap-3" :data-testid="`keys-${slug}`">
    <div class="flex items-center gap-3">
      <h3 v-if="!embedded" class="text-sm font-medium">API keys</h3>
      <RouterLink
        :to="environmentPath(projectId, environmentId, 'keys')"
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

    <Dialog v-model:open="createOpen">
      <DialogContent>
        <form class="flex flex-col gap-4" @submit.prevent="create">
          <DialogHeader>
            <DialogTitle>{{
              environmentName
                ? `Create API key in ${environmentName}`
                : "Create API key"
            }}</DialogTitle>
            <DialogDescription>
              The key sends data to this environment only.
            </DialogDescription>
          </DialogHeader>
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
          <DialogFooter>
            <Button
              type="submit"
              :data-testid="`key-submit-${slug}`"
              :disabled="pending || name.trim() === ''"
            >
              Create
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>

    <Dialog :open="secret !== null">
      <DialogContent
        class="max-h-[90vh] grid-cols-[minmax(0,1fr)] overflow-y-auto sm:max-w-xl"
        :show-close-button="false"
        @escape-key-down.prevent
        @pointer-down-outside.prevent
        @interact-outside.prevent
      >
        <DialogHeader>
          <DialogTitle>Copy your API key</DialogTitle>
          <DialogDescription>
            Only a hash is stored: if you lose it, create a new one.
          </DialogDescription>
        </DialogHeader>
        <KeySetup v-if="secret !== null" :secret="secret" :slug="slug" />
        <DialogFooter>
          <Button as-child variant="outline">
            <RouterLink
              :to="environmentPath(projectId, environmentId)"
              :data-testid="`key-open-${slug}`"
              @click="secret = null"
              >Open this environment</RouterLink
            >
          </Button>
          <Button :data-testid="`key-done-${slug}`" @click="secret = null">
            I have copied it
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>

    <Dialog
      :open="revokeTarget !== null"
      @update:open="(open) => !open && (revokeTarget = null)"
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Revoke "{{ revokeTarget?.name }}"?</DialogTitle>
          <DialogDescription>
            Services that use this key stop sending data at once. This cannot be
            undone.
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" @click="revokeTarget = null">Cancel</Button>
          <Button
            variant="destructive"
            :data-testid="`key-revoke-confirm-${slug}`"
            :disabled="pending"
            @click="revoke"
          >
            Revoke
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
</template>
