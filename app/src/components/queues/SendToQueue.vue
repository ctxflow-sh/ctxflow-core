<script setup lang="ts">
/**
 * "Send to queue": adds turns to an annotation queue, by trace id or by the filter of a list. A filter is read
 * on by cursor until the server has no more, with the counts so far and a way to stop.
 */
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { ListPlus } from "@lucide/vue";
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { RouterLink } from "vue-router";
import SelectField from "@/components/views/SelectField.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { useOrgRole } from "@/composables/useOrgRole";
import { errorMessage } from "@/lib/errors";
import { environmentPath } from "@/lib/nav";
import {
  NOTHING_ADDED,
  addSummary,
  addedUp,
  isQueueFull,
  type AddProgress,
  type TurnSelection,
} from "@/lib/queues";
import {
  listAnnotationQueuesOptions,
  listAnnotationQueuesQueryKey,
} from "@/generated/api/@tanstack/vue-query.gen";
import { addAnnotationQueueItems } from "@/generated/api/sdk.gen";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  /** What to add; asked once when the adding starts, so that every request has the same filter. */
  selection: () => TurnSelection;
  /** What is added, for the dialog: "this turn", "the traces that match the filters". */
  what: string;
  /** The queue API cannot take a filter in use: no adding. The page says why, in the element `describedby`. */
  blocked?: boolean;
  describedby?: string;
}>();

const { can } = useOrgRole();
const open = ref(false);
const path = computed(() => ({
  projectId: props.projectId,
  environmentId: props.environmentId,
}));
const queues = useQuery(
  computed(() => ({
    ...listAnnotationQueuesOptions({ path: path.value }),
    enabled: open.value,
  })),
);
const queryClient = useQueryClient();
const queueId = ref("");
watch(
  () => queues.data.value,
  (list) => {
    if (!list?.some((q) => q.id === queueId.value))
      queueId.value = list?.[0]?.id ?? "";
  },
);

type State = "idle" | "running" | "done" | "stopped" | "full" | "failed";
const state = ref<State>("idle");
const progress = ref<AddProgress>(NOTHING_ADDED);
const failure = ref("");
let stopAsked = false;
/** The filter and the queue of the adding under way: a resume sends the same. */
let sent: { queueId: string; selection: TurnSelection } | null = null;

async function run(): Promise<void> {
  const target = sent;
  if (target === null) return;
  state.value = "running";
  failure.value = "";
  stopAsked = false;
  try {
    do {
      const { cursor } = progress.value;
      const { data } = await addAnnotationQueueItems({
        path: { ...path.value, queueId: target.queueId },
        body: {
          ...target.selection,
          ...(cursor === null ? {} : { cursor }),
        },
        throwOnError: true,
      });
      progress.value = addedUp(progress.value, data);
    } while (progress.value.cursor !== null && !stopAsked);
    if (progress.value.queueFull) state.value = "full";
    else state.value = progress.value.cursor === null ? "done" : "stopped";
  } catch (e) {
    state.value = isQueueFull(e) ? "full" : "failed";
    failure.value = errorMessage(e, "Could not add the turns.");
  }
  await queryClient.invalidateQueries({
    queryKey: listAnnotationQueuesQueryKey({ path: path.value }),
  });
  await queryClient.invalidateQueries({
    queryKey: [{ _id: "listAnnotationQueueConversations" }],
  });
}

function start(): void {
  if (queueId.value === "" || state.value === "running") return;
  sent = { queueId: queueId.value, selection: props.selection() };
  progress.value = NOTHING_ADDED;
  void run();
}
function stop(): void {
  stopAsked = true;
}
function show(): void {
  if (props.blocked === true) return;
  if (state.value !== "running") state.value = "idle";
  open.value = true;
}
// A closed dialog or a page that is left stops after the request in flight.
watch(open, (isOpen) => {
  if (!isOpen) stop();
});
onBeforeUnmount(stop);

const queuesHref = computed(() =>
  environmentPath(props.projectId, props.environmentId, "evals/queues"),
);
</script>

<template>
  <div v-if="can({ score: ['annotate'] })" class="contents">
    <Button
      variant="outline"
      size="sm"
      class="shrink-0 aria-disabled:cursor-not-allowed aria-disabled:opacity-50"
      :aria-disabled="blocked"
      :aria-describedby="blocked ? describedby : undefined"
      data-testid="queue-add-open"
      @click="show"
      ><ListPlus aria-hidden="true" />Send to queue</Button
    >
    <Dialog v-model:open="open">
      <DialogContent data-testid="queue-add-dialog">
        <form class="flex min-w-0 flex-col gap-4" @submit.prevent="start">
          <DialogHeader>
            <DialogTitle>Send to queue</DialogTitle>
            <DialogDescription>
              Adds {{ what }} to an annotation queue. A turn is in a queue once.
            </DialogDescription>
          </DialogHeader>
          <ViewError
            v-if="queues.isError.value"
            what="the queues"
            @retry="void queues.refetch()"
          />
          <p
            v-else-if="queues.data.value && queues.data.value.length === 0"
            class="text-sm"
            data-testid="queue-add-none"
          >
            There is no queue yet.
            <RouterLink
              :to="queuesHref"
              class="text-primary underline underline-offset-2"
              >Create a queue</RouterLink
            >
          </p>
          <SelectField
            v-else-if="queues.data.value"
            v-model="queueId"
            stacked
            label="Queue"
            testid="queue-add-queue"
            :options="
              queues.data.value.map((q) => ({ value: q.id, label: q.name }))
            "
          />
          <div
            role="status"
            :class="[
              'flex flex-col gap-1 text-sm',
              state === 'idle' && 'sr-only',
            ]"
          >
            <p
              v-if="state === 'running'"
              class="tabular-nums"
              data-testid="queue-add-progress"
            >
              Adding… {{ addSummary(progress) }}
            </p>
            <div
              v-else-if="state !== 'idle'"
              class="flex flex-col gap-1"
              :data-outcome="state"
              data-testid="queue-add-result"
            >
              <p class="tabular-nums">{{ addSummary(progress) }}</p>
              <p v-if="state === 'stopped'" class="text-warning">
                Stopped. The rest of the filter was not read and is not in the
                queue.
              </p>
              <p v-else-if="state === 'full'" class="text-warning">
                The queue is full. The rest of the filter was not read: more
                turns can match, and they are not in the queue.
              </p>
              <p v-else-if="state === 'failed'" class="text-destructive">
                Not finished: {{ failure }}
              </p>
            </div>
          </div>
          <DialogFooter>
            <Button
              v-if="state === 'running'"
              type="button"
              variant="outline"
              data-testid="queue-add-stop"
              @click="stop"
              >Stop</Button
            >
            <template v-else>
              <Button
                type="button"
                variant="outline"
                data-testid="queue-add-close"
                @click="open = false"
                >Close</Button
              >
              <Button
                v-if="state === 'stopped' || state === 'failed'"
                type="button"
                data-testid="queue-add-continue"
                @click="void run()"
                >Continue</Button
              >
              <Button
                v-else-if="state === 'idle'"
                type="submit"
                :disabled="queueId === ''"
                data-testid="queue-add-submit"
                >Add to queue</Button
              >
            </template>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  </div>
</template>
