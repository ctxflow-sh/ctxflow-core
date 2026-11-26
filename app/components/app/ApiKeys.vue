<script setup lang="ts">
/** API keys of one environment: list, create (secret shown once) and revoke. */
import { toast } from "vue-sonner";
import { Badge } from "@/components/ui/badge";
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
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import KeySetup from "@/components/app/KeySetup.vue";
import KeyRejection from "@/components/views/KeyRejection.vue";
import { pendingRejection } from "#shared/api-keys";
import { errorMessage } from "@/lib/errors";
import { environmentPath } from "@/lib/nav";
import type { ApiKeySummary, CreatedApiKey } from "~~/shared/tenancy";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  /** Slug of the environment, used in test ids. */
  slug: string;
}>();

const { can } = useOrgRole();
const base = computed(
  () =>
    `/api/projects/${encodeURIComponent(props.projectId)}/environments/${encodeURIComponent(props.environmentId)}/api-keys`,
);
const { data: keys, refresh } = await useFetch<ApiKeySummary[]>(base, {
  key: `api-keys-${props.environmentId}`,
});

// Rejections older than an hour hide once the client clock runs.
const now = useClientNow();

const createOpen = ref(false);
const name = ref("");
const pending = ref(false);
/** Full secret of the key just created. Lives only in this ref; never persisted. */
const secret = ref<string | null>(null);
const revokeTarget = ref<{ id: string; name: string } | null>(null);

function formatDate(value: string | null): string {
  return value === null ? "Never" : value.slice(0, 16).replace("T", " ");
}

async function create(): Promise<void> {
  if (name.value.trim() === "" || pending.value) return;
  pending.value = true;
  try {
    const created = await $fetch<CreatedApiKey>(base.value, {
      method: "POST",
      body: { name: name.value },
    });
    secret.value = created.secret;
    createOpen.value = false;
    name.value = "";
    await refresh();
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
    await $fetch(`${base.value}/${encodeURIComponent(target.id)}/revoke`, {
      method: "POST",
    });
    revokeTarget.value = null;
    await refresh();
  } catch (e) {
    toast.error(errorMessage(e, "Could not revoke the API key."));
  } finally {
    pending.value = false;
  }
}
</script>

<template>
  <div class="flex flex-col gap-3" :data-testid="`keys-${slug}`">
    <div class="flex items-center justify-between">
      <h3 class="text-sm font-medium">API keys</h3>
      <Button
        v-if="can({ apiKey: ['create'] })"
        size="sm"
        :data-testid="`key-create-${slug}`"
        @click="createOpen = true"
      >
        Create key
      </Button>
    </div>

    <Table :data-testid="`key-list-${slug}`">
      <TableHeader>
        <TableRow>
          <TableHead>Name</TableHead>
          <TableHead>Key</TableHead>
          <TableHead>Created</TableHead>
          <TableHead>Last used</TableHead>
          <TableHead>Status</TableHead>
          <TableHead class="text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        <TableRow v-if="!keys?.length">
          <TableCell colspan="6" class="text-muted-foreground">
            No API keys yet.
          </TableCell>
        </TableRow>
        <TableRow
          v-for="key in keys"
          :key="key.id"
          :data-testid="`key-row-${key.id}`"
        >
          <TableCell>{{ key.name }}</TableCell>
          <TableCell class="font-mono text-[13px]">{{ key.prefix }}…</TableCell>
          <TableCell>{{ formatDate(key.createdAt) }}</TableCell>
          <TableCell>{{ formatDate(key.lastUsedAt) }}</TableCell>
          <TableCell>
            <Badge
              :variant="key.revokedAt === null ? 'soft' : 'outline'"
              :data-testid="`key-status-${key.id}`"
            >
              {{ key.revokedAt === null ? "Active" : "Revoked" }}
            </Badge>
            <KeyRejection
              :rejection="pendingRejection(key, now ?? undefined)"
              :testid="`key-rejected-${key.id}`"
              class="mt-1 flex"
            />
          </TableCell>
          <TableCell class="text-right">
            <Button
              v-if="key.revokedAt === null && can({ apiKey: ['revoke'] })"
              variant="outline"
              size="xs"
              :data-testid="`key-revoke-${key.id}`"
              @click="revokeTarget = { id: key.id, name: key.name }"
            >
              Revoke
            </Button>
          </TableCell>
        </TableRow>
      </TableBody>
    </Table>

    <Dialog v-model:open="createOpen">
      <DialogContent>
        <form class="flex flex-col gap-4" @submit.prevent="create">
          <DialogHeader>
            <DialogTitle>Create API key</DialogTitle>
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
            <NuxtLink
              :to="environmentPath(projectId, environmentId)"
              :data-testid="`key-open-${slug}`"
              @click="secret = null"
              >Open this environment</NuxtLink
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
