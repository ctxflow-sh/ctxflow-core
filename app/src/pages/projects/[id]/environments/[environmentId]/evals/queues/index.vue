<script setup lang="ts">
/** The annotation queues of an environment (route `/evals/queues`): what each asks for and how far it is. */
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { Plus } from "@lucide/vue";
import { computed, ref } from "vue";
import { RouterLink, useRoute } from "vue-router";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import EdgePage from "@/components/app/EdgePage.vue";
import QueueDialog from "@/components/queues/QueueDialog.vue";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import LinkTabs from "@/components/views/LinkTabs.vue";
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import Toolbar from "@/components/views/Toolbar.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Skeleton } from "@/components/ui/skeleton";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useOrgRole } from "@/composables/useOrgRole";
import { errorMessage } from "@/lib/errors";
import { evalsTabs } from "@/lib/evals";
import {
  archiveAnnotationQueueMutation,
  deleteAnnotationQueueMutation,
  listAnnotationQueuesOptions,
  listAnnotationQueuesQueryKey,
} from "@/generated/api/@tanstack/vue-query.gen";
import type { EvalsQueueBody as Queue } from "@/generated/api/types.gen";

const env = useEnvironmentView();
useTitle(() => `Queues · ${env.environmentName.value} · ctxflow`);
const route = useRoute();
const path = { projectId: env.projectId, environmentId: env.environmentId };
const { can } = useOrgRole();
const canManage = computed(() => can({ score: ["annotate"] }));
const canDelete = computed(() => can({ score: ["configure"] }));

const queues = useQuery({
  ...listAnnotationQueuesOptions({ path, query: { includeArchived: true } }),
  refetchOnMount: "always",
});
const showArchived = ref(false);
const anyArchived = computed(
  () => queues.data.value?.some((q) => q.archivedAt !== null) ?? false,
);
const listed = computed(
  () =>
    queues.data.value?.filter(
      (q) => showArchived.value || q.archivedAt === null,
    ) ?? [],
);
const queryClient = useQueryClient();
const notice = ref("");
const failure = ref("");
function reread(): Promise<void> {
  return queryClient.invalidateQueries({
    queryKey: listAnnotationQueuesQueryKey({ path }),
  });
}
async function done(message: string): Promise<void> {
  notice.value = message;
  failure.value = "";
  await reread();
}

const dialogOpen = ref(false);
const renaming = ref<Queue | null>(null);
function openDialog(queue: Queue | null): void {
  notice.value = "";
  renaming.value = queue;
  dialogOpen.value = true;
}

const archive = useMutation(archiveAnnotationQueueMutation());
const remove = useMutation(deleteAnnotationQueueMutation());
/** What is being confirmed: the queue stays while its dialog closes, so that the text does not change. */
const target = ref<Queue | null>(null);
const archiveOpen = ref(false);
const deleteOpen = ref(false);
function confirmOn(queue: Queue, verb: "archive" | "delete"): void {
  notice.value = "";
  target.value = queue;
  // Turns may have been done since the list was read: the dialog says the number of now.
  void reread();
  (verb === "archive" ? archiveOpen : deleteOpen).value = true;
}
const createButton = ref<InstanceType<typeof Button> | null>(null);
/** The row of an archived or deleted queue is gone, so its button cannot take the focus back: Create queue does. */
let gone = false;
function restoreFocus(event: Event): void {
  if (!gone) return;
  gone = false;
  const el: unknown = createButton.value?.$el;
  if (!(el instanceof HTMLElement)) return;
  event.preventDefault();
  el.focus();
}
/** Takes the confirmed queue off the list, closes its dialog and says how it went. */
async function takeOff(
  write: (at: { path: typeof path & { queueId: string } }) => Promise<unknown>,
  verb: "archive" | "delete",
): Promise<void> {
  const queue = target.value;
  if (queue === null) return;
  const close = (): void => {
    archiveOpen.value = false;
    deleteOpen.value = false;
  };
  notice.value = "";
  failure.value = "";
  try {
    await write({ path: { ...path, queueId: queue.id } });
    gone = true;
    close();
    await done(`Queue "${queue.name}" ${verb}d.`);
  } catch (e) {
    close();
    failure.value = errorMessage(e, `Could not ${verb} the queue.`);
    await reread();
  }
}
const pending = computed(() => {
  const now = queues.data.value?.find((q) => q.id === target.value?.id);
  const n = (now ?? target.value)?.counts.pending ?? 0;
  return n === 1 ? "1 turn is pending" : `${n} turns are pending`;
});
</script>

<template>
  <EnvironmentBoundary :env="env">
    <EdgePage data-testid="queues-list">
      <ViewHeader title="Evals" />
      <Toolbar>
        <template #leading>
          <LinkTabs
            :tabs="evalsTabs(env.pathOf)"
            current="queues"
            label="Evals"
            testid="evals-tabs"
            item-testid="evals-tab-"
          />
        </template>
        <template #trailing>
          <Button
            v-if="canManage"
            ref="createButton"
            size="sm"
            data-testid="queue-create"
            @click="openDialog(null)"
            ><Plus />Create queue</Button
          >
        </template>
      </Toolbar>
      <p class="border-b border-border px-4 py-2 text-sm text-muted-foreground">
        A queue is a list of turns that people review one by one. Fill it from a
        turn, or from Conversations and Traces with "Send to queue".
      </p>
      <div
        v-if="anyArchived"
        class="flex items-center gap-2 border-b border-border px-4 py-2"
      >
        <Switch
          id="show-archived"
          v-model="showArchived"
          data-testid="queues-show-archived"
        />
        <Label for="show-archived" class="text-sm font-normal"
          >Show archived</Label
        >
      </div>
      <p
        role="status"
        :class="
          notice
            ? 'border-b border-border px-4 py-2 text-sm text-success'
            : 'sr-only'
        "
        data-testid="queue-notice"
      >
        {{ notice }}
      </p>
      <p
        v-if="failure"
        role="alert"
        class="border-b border-border px-4 py-2 text-sm text-destructive"
        data-testid="queue-error"
      >
        {{ failure }}
      </p>
      <ViewError
        v-if="queues.isError.value && !queues.data.value"
        class="m-4"
        what="the queues"
        @retry="void queues.refetch()"
      />
      <div
        v-else-if="!queues.data.value"
        class="flex flex-col gap-2 p-4"
        aria-busy="true"
      >
        <Skeleton class="h-14 w-full" />
        <Skeleton class="h-14 w-full" />
      </div>
      <PanelEmpty v-else-if="listed.length === 0" data-testid="queues-empty">
        {{ anyArchived ? "No active queue." : "No queue yet."
        }}<template v-if="canManage">
          Create one, then send turns to it.</template
        >
      </PanelEmpty>
      <ul v-else class="divide-y divide-border border-b border-border">
        <li
          v-for="q in listed"
          :key="q.id"
          class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 py-3"
          :data-queue="q.name"
          data-testid="queue-row"
        >
          <div class="min-w-0 flex-1 basis-60">
            <RouterLink
              :to="`${route.path}/${encodeURIComponent(q.id)}`"
              class="-my-0.5 inline-block rounded-sm py-0.5 text-sm font-medium break-words text-primary underline-offset-2 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50"
              data-testid="queue-open"
              >{{ q.name }}</RouterLink
            >
            <Badge
              v-if="q.archivedAt !== null"
              variant="secondary"
              class="ml-2"
              data-testid="queue-archived-mark"
              >Archived</Badge
            >
            <p class="text-[13px] break-words text-muted-foreground">
              {{
                q.fields.length > 0
                  ? `Asks for ${q.fields.map((f) => f.name).join(", ")}`
                  : "Asks for no field now: removed, or text fields with text storage off"
              }}
            </p>
          </div>
          <p class="text-sm tabular-nums" data-testid="queue-counts">
            {{ q.counts.pending }} pending · {{ q.counts.done }} done ·
            {{ q.counts.skipped }} skipped
          </p>
          <div v-if="canManage || canDelete" class="flex gap-2">
            <Button
              v-if="canManage && q.archivedAt === null"
              variant="outline"
              size="sm"
              :aria-label="`Rename ${q.name}`"
              data-testid="queue-rename"
              @click="openDialog(q)"
              >Rename</Button
            >
            <Button
              v-if="canManage && q.archivedAt === null"
              variant="outline"
              size="sm"
              :aria-label="`Archive ${q.name}`"
              data-testid="queue-archive"
              @click="confirmOn(q, 'archive')"
              >Archive</Button
            >
            <Button
              v-if="canDelete"
              variant="outline"
              size="sm"
              :aria-label="`Delete ${q.name}`"
              data-testid="queue-delete"
              @click="confirmOn(q, 'delete')"
              >Delete</Button
            >
          </div>
        </li>
      </ul>
      <QueueDialog
        v-model:open="dialogOpen"
        v-bind="path"
        :queue="renaming"
        @saved="done"
      />
      <ConfirmDialog
        v-model:open="archiveOpen"
        :title="`Archive &quot;${target?.name ?? ''}&quot;?`"
        description="The queue leaves the list and can no longer be worked. Its scores are kept."
        confirm-label="Archive"
        :loading="archive.isPending.value"
        testid="queue-archive"
        @confirm="takeOff(archive.mutateAsync, 'archive')"
        @close-auto-focus="restoreFocus"
      />
      <ConfirmDialog
        v-model:open="deleteOpen"
        :title="`Delete &quot;${target?.name ?? ''}&quot;?`"
        :description="`${pending}. The queue and its list of turns are deleted. The scores given in it stay. This cannot be undone.`"
        confirm-label="Delete"
        loading-label="Deleting…"
        :loading="remove.isPending.value"
        testid="queue-delete"
        @confirm="takeOff(remove.mutateAsync, 'delete')"
        @close-auto-focus="restoreFocus"
      />
    </EdgePage>
  </EnvironmentBoundary>
</template>
