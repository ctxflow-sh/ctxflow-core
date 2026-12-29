<script setup lang="ts">
/** Form of an annotation queue: name and fields to create one, the name alone to rename one. */
import { useMutation, useQuery } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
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
import { useDialogSubmit } from "@/composables/useDialogSubmit";
import { VALUE_TYPE_LABELS } from "@/lib/scores";
import {
  createAnnotationQueueMutation,
  listScoreConfigsOptions,
  renameAnnotationQueueMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import type { EvalsQueueBody as Queue } from "@/generated/api/types.gen";

const open = defineModel<boolean>("open", { required: true });
const props = defineProps<{
  projectId: string;
  environmentId: string;
  /** The queue to rename; null to create one. */
  queue: Queue | null;
}>();
const emit = defineEmits<{ saved: [message: string] }>();

const name = ref("");
const picked = ref<string[]>([]);
const fields = useQuery(
  computed(() => ({
    ...listScoreConfigsOptions({ path: { projectId: props.projectId } }),
    enabled: open.value && props.queue === null,
  })),
);
/** A queue asks for fields of an answer that people are offered. */
const offered = computed(() =>
  (fields.data.value ?? []).filter(
    (f) => f.annotatable && f.appliesTo === "answer",
  ),
);

const create = useMutation(createAnnotationQueueMutation());
const rename = useMutation(renameAnnotationQueueMutation());
const saving = computed(() => create.isPending.value || rename.isPending.value);
const incomplete = computed(
  () =>
    name.value.trim() === "" ||
    (props.queue === null && picked.value.length === 0),
);

async function save(): Promise<string> {
  const path = {
    projectId: props.projectId,
    environmentId: props.environmentId,
  };
  if (props.queue !== null) {
    const renamed = await rename.mutateAsync({
      path: { ...path, queueId: props.queue.id },
      body: { name: name.value },
    });
    return `Queue renamed to "${renamed.name}".`;
  }
  const added = await create.mutateAsync({
    path,
    body: {
      name: name.value,
      // In the order of the fields of the project.
      fieldIds: offered.value
        .filter((f) => picked.value.includes(f.id))
        .map((f) => f.id),
    },
  });
  return `Queue "${added.name}" created.`;
}

const { error, submit } = useDialogSubmit({
  open,
  blocked: () => saving.value || incomplete.value,
  save,
  saved: (message) => emit("saved", message),
  fallback: "Could not save the queue.",
});

watch(open, (isOpen) => {
  if (!isOpen) return;
  name.value = props.queue?.name ?? "";
  picked.value = [];
  error.value = "";
});

function toggle(id: string, on: boolean): void {
  picked.value = on
    ? [...picked.value, id]
    : picked.value.filter((p) => p !== id);
}
</script>

<template>
  <Dialog v-model:open="open">
    <DialogContent
      class="max-h-[90vh] overflow-y-auto"
      data-testid="queue-dialog"
    >
      <form class="flex min-w-0 flex-col gap-4" @submit.prevent="submit">
        <DialogHeader>
          <DialogTitle>{{
            queue === null ? "Create a queue" : `Rename "${queue.name}"`
          }}</DialogTitle>
          <DialogDescription>
            A queue is a list of turns that people review one by one.
          </DialogDescription>
        </DialogHeader>
        <div class="flex flex-col gap-1.75">
          <Label for="queue-name">Name</Label>
          <Input
            id="queue-name"
            v-model="name"
            maxlength="80"
            autocomplete="off"
            placeholder="Weekly review"
            data-testid="queue-name"
            :disabled="saving"
          />
        </div>
        <fieldset v-if="queue === null" class="flex flex-col gap-2">
          <legend class="mb-1 text-sm font-medium">Fields to fill</legend>
          <p class="text-[13px] text-muted-foreground">
            The form of the queue asks for these only. They cannot change later.
          </p>
          <p v-if="fields.isError.value" class="text-sm text-destructive">
            Could not load the fields.
          </p>
          <p
            v-else-if="fields.data.value && offered.length === 0"
            class="text-sm text-muted-foreground"
          >
            This project has no field to fill. Add one in the evals settings.
          </p>
          <label
            v-for="f in offered"
            :key="f.id"
            class="flex min-w-0 items-start gap-2 text-sm"
            :data-field="f.name"
            data-testid="queue-field"
          >
            <Checkbox
              class="mt-0.5"
              :model-value="picked.includes(f.id)"
              :aria-label="f.name"
              @update:model-value="toggle(f.id, $event === true)"
            />
            <span class="min-w-0 break-words">
              <span class="font-medium">{{ f.name }}</span>
              <span class="text-muted-foreground">
                · {{ VALUE_TYPE_LABELS[f.valueType] }}
                <template v-if="f.description">
                  · {{ f.description }}</template
                ></span
              >
            </span>
          </label>
        </fieldset>
        <p
          v-if="error"
          role="alert"
          class="text-sm text-destructive"
          data-testid="queue-dialog-error"
        >
          {{ error }}
        </p>
        <DialogFooter>
          <Button type="button" variant="outline" @click="open = false"
            >Cancel</Button
          >
          <Button
            type="submit"
            :disabled="saving || incomplete"
            data-testid="queue-save"
            >{{ queue === null ? "Create queue" : "Save" }}</Button
          >
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>
