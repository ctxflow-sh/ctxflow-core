<script setup lang="ts">
/**
 * Model connections of a project: the provider and the API key that ctxflow calls a model with. Lists them, and lets
 * an owner or an admin add one, test it, replace its key and delete it. A key is typed once and never comes back; the
 * result of an action shows in the section itself.
 */
import { Plus } from "@lucide/vue";
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { computed, ref } from "vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import ModelConnectionDialog from "@/components/app/ModelConnectionDialog.vue";
import ModelConnectionRow from "@/components/app/ModelConnectionRow.vue";
import QueryState from "@/components/app/QueryState.vue";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import SettingsSection from "@/components/views/SettingsSection.vue";
import { useClientNow } from "@/composables/useClientNow";
import { useOrgRole } from "@/composables/useOrgRole";
import { OWNER_OR_ADMIN_ONLY } from "@/lib/account-data";
import { errorMessage } from "@/lib/errors";
import { CONNECTION_MODELS_KEY } from "@/lib/model-connections";
import {
  deleteLlmConnectionMutation,
  listLlmConnectionsOptions,
} from "@/generated/api/@tanstack/vue-query.gen";
import type { LlmconnectionsConnectionBody as Connection } from "@/generated/api/types.gen";

const props = defineProps<{ projectId: string }>();

const { can } = useOrgRole();
const canConfigure = computed(() => can({ llmConnection: ["configure"] }));
const now = useClientNow();
const queryClient = useQueryClient();
const options = listLlmConnectionsOptions({
  path: { projectId: props.projectId },
});
const connections = useQuery(options);

/** What the last action did, shown above the list until the next one. */
const notice = ref("");
async function done(message: string): Promise<void> {
  notice.value = message;
  await queryClient.invalidateQueries({ queryKey: options.queryKey });
}

/** The add and replace-key dialog: closed, adding (`null`) or replacing the key of a connection. */
const dialogOpen = ref(false);
const editing = ref<Connection | null>(null);
/** How many times the key of a connection was replaced here: each time, its last test result no longer holds. */
const keyRevisions = ref<Record<string, number>>({});
function saved(message: string): Promise<void> {
  const id = editing.value?.id;
  if (id !== undefined) {
    keyRevisions.value[id] = (keyRevisions.value[id] ?? 0) + 1;
    // The models read with the earlier key no longer hold, even when both keys end the same.
    queryClient.removeQueries({ queryKey: [CONNECTION_MODELS_KEY] });
  }
  return done(message);
}
function openDialog(connection: Connection | null): void {
  notice.value = "";
  editing.value = connection;
  dialogOpen.value = true;
}

const removeConnection = useMutation(deleteLlmConnectionMutation());
const deleteTarget = ref<Connection | null>(null);
const deleteError = ref("");
const deleteOpen = computed({
  get: () => deleteTarget.value !== null,
  set: (open) => {
    if (!open) deleteTarget.value = null;
  },
});
function askDelete(connection: Connection): void {
  notice.value = "";
  deleteError.value = "";
  deleteTarget.value = connection;
}
async function confirmDelete(): Promise<void> {
  const target = deleteTarget.value;
  if (target === null) return;
  deleteError.value = "";
  try {
    await removeConnection.mutateAsync({
      path: { projectId: props.projectId, connectionId: target.id },
    });
    deleteTarget.value = null;
    await done(`"${target.name}" deleted.`);
  } catch (e) {
    deleteError.value = errorMessage(e, "Could not delete the connection.");
  }
}

const addButton = ref<InstanceType<typeof Button> | null>(null);
/** The row of a deleted connection is gone, so its button cannot take the focus back: Add connection does. */
function restoreFocus(event: Event): void {
  const el: unknown = addButton.value?.$el;
  if (notice.value === "" || !(el instanceof HTMLElement)) return;
  event.preventDefault();
  el.focus();
}
</script>

<template>
  <SettingsSection
    title="Model connections"
    :count="connections.data.value?.length"
    data-testid="llm-connections"
  >
    <template #actions>
      <Button
        v-if="canConfigure"
        ref="addButton"
        size="xs"
        data-testid="llm-connection-add"
        @click="openDialog(null)"
        ><Plus />Add connection</Button
      >
    </template>

    <p class="border-b border-border px-3.5 py-2 text-sm text-muted-foreground">
      ctxflow calls a model with these keys, and your provider bills you. A key
      is encrypted and is never shown again.
      <span v-if="!canConfigure" data-testid="llm-connections-readonly">{{
        OWNER_OR_ADMIN_ONLY
      }}</span>
    </p>

    <p
      role="status"
      :class="
        notice && 'border-b border-border px-3.5 py-2 text-sm text-success'
      "
      data-testid="llm-connections-notice"
    >
      {{ notice }}
    </p>

    <QueryState
      :pending="connections.isPending.value"
      :error="connections.error.value"
      @retry="connections.refetch()"
    >
      <template #loading>
        <div class="flex flex-col gap-2 px-3.5 py-3" aria-busy="true">
          <span class="sr-only">Loading…</span>
          <Skeleton v-for="n in 2" :key="n" class="h-12 w-full" />
        </div>
      </template>
      <p
        v-if="connections.data.value?.length === 0"
        class="border-b border-border px-3.5 py-6 text-sm text-muted-foreground"
        data-testid="llm-connections-empty"
      >
        No model connection yet.<template v-if="canConfigure">
          Add one with your API key so that ctxflow can call a model.</template
        >
      </p>
      <ul v-else class="divide-y divide-border border-b border-border">
        <ModelConnectionRow
          v-for="connection in connections.data.value"
          :key="connection.id"
          :project-id="projectId"
          :connection="connection"
          :key-revision="keyRevisions[connection.id] ?? 0"
          :can-configure="canConfigure"
          :now="now"
          @replace-key="openDialog(connection)"
          @delete="askDelete(connection)"
        />
      </ul>
    </QueryState>

    <ModelConnectionDialog
      v-model:open="dialogOpen"
      :project-id="projectId"
      :connection="editing"
      @saved="saved"
    />

    <ConfirmDialog
      v-model:open="deleteOpen"
      :title="`Delete &quot;${deleteTarget?.name ?? ''}&quot;?`"
      description="The connection and its key are deleted. This cannot be undone."
      :loading="removeConnection.isPending.value"
      testid="llm-connection-delete"
      @confirm="confirmDelete"
      @close-auto-focus="restoreFocus"
    >
      <p
        v-if="deleteError"
        role="alert"
        class="text-destructive"
        data-testid="llm-connection-delete-error"
      >
        {{ deleteError }}
      </p>
    </ConfirmDialog>
  </SettingsSection>
</template>
