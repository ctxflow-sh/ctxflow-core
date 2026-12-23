<script setup lang="ts">
/**
 * Annotation fields of a project: what a person can fill on a turn. An owner or an admin adds, describes,
 * orders, shows or hides, removes (archives) and restores them; every other role reads them.
 */
import { ArrowDown, ArrowUp, Plus } from "@lucide/vue";
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { computed, nextTick, ref } from "vue";
import AnnotationFieldDialog from "@/components/app/AnnotationFieldDialog.vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import QueryState from "@/components/app/QueryState.vue";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import SettingsSection from "@/components/views/SettingsSection.vue";
import { useOrgRole } from "@/composables/useOrgRole";
import { OWNER_OR_ADMIN_ONLY } from "@/lib/account-data";
import {
  APPLIES_TO_LABELS,
  fieldErrorMessage,
  VALUE_TYPE_LABELS,
} from "@/lib/scores";
import {
  archiveScoreConfigMutation,
  listScoreConfigsOptions,
  listScoreConfigsQueryKey,
  restoreScoreConfigMutation,
  updateScoreConfigMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import type { EvalsFieldBody as Field } from "@/generated/api/types.gen";

const props = defineProps<{ projectId: string }>();

const { can } = useOrgRole();
const canConfigure = computed(() => can({ score: ["configure"] }));
const queryClient = useQueryClient();
const fields = useQuery(
  listScoreConfigsOptions({
    path: { projectId: props.projectId },
    query: { includeArchived: true },
  }),
);
const active = computed(() =>
  (fields.data.value ?? []).filter((f) => f.archivedAt === null),
);
const removed = computed(() =>
  (fields.data.value ?? []).filter((f) => f.archivedAt !== null),
);

const notice = ref("");
const failure = ref("");
/** Reads the fields again, for every screen that lists them. */
function reread(): Promise<void> {
  return queryClient.invalidateQueries({
    queryKey: listScoreConfigsQueryKey({
      path: { projectId: props.projectId },
    }),
  });
}
async function done(message: string): Promise<void> {
  notice.value = message;
  failure.value = "";
  await reread();
}

const update = useMutation(updateScoreConfigMutation());
const archive = useMutation(archiveScoreConfigMutation());
const restore = useMutation(restoreScoreConfigMutation());
/** A change of a row is on its way. Its own flag: the focus goes back to a button as soon as it ends. */
const busy = ref(false);
const path = (f: Field) => ({ projectId: props.projectId, configId: f.id });

/** Runs a change of a row; a failure shows in the section and the list is read again. */
async function run(
  change: () => Promise<string>,
  /** Said before the reason of a failure, when the reason alone does not say what was left undone. */
  context = "",
): Promise<void> {
  if (busy.value) return;
  notice.value = "";
  failure.value = "";
  busy.value = true;
  try {
    await done(await change());
  } catch (e) {
    const reason = fieldErrorMessage(e, "Could not change the field.");
    failure.value = context === "" ? reason : `${context} ${reason}`;
    await reread();
  } finally {
    busy.value = false;
  }
}

const list = ref<HTMLElement | null>(null);
/**
 * Moves a field one place. Each position is a request of its own, so it works from whatever positions are
 * stored (a failed move can leave two fields with the same one): positions in order are swapped, and any
 * others are numbered again. A moved row is rendered again: the focus goes back to the button that moved it,
 * or to its twin.
 */
async function move(index: number, step: -1 | 1): Promise<void> {
  const field = active.value[index];
  const other = active.value[index + step];
  if (field === undefined || other === undefined || busy.value) return;
  const order = [...active.value];
  order[index] = other;
  order[index + step] = field;
  const stored = active.value.map((f) => f.position);
  const inOrder = stored.every((p, i) => i === 0 || p > (stored[i - 1] ?? p));
  await run(async () => {
    for (const [i, moved] of order.entries()) {
      const position = inOrder ? (stored[i] ?? i) : i;
      if (moved.position !== position)
        await update.mutateAsync({ path: path(moved), body: { position } });
    }
    return `"${field.name}" moved ${step < 0 ? "up" : "down"}.`;
  }, "The move was not completed. Check the order and move again.");
  await nextTick();
  const row = list.value?.querySelector(`[data-field-id="${field.id}"]`);
  const [same, twin] = step < 0 ? ["up", "down"] : ["down", "up"];
  const button =
    row?.querySelector<HTMLButtonElement>(
      `[data-testid="score-field-${same}"]:not(:disabled)`,
    ) ??
    row?.querySelector<HTMLButtonElement>(
      `[data-testid="score-field-${twin}"]`,
    );
  button?.focus();
}

function setAnnotatable(field: Field, annotatable: boolean): Promise<void> {
  return run(async () => {
    await update.mutateAsync({ path: path(field), body: { annotatable } });
    return annotatable
      ? `"${field.name}" is shown when annotating.`
      : `"${field.name}" is hidden when annotating.`;
  });
}

const dialogOpen = ref(false);
const editing = ref<Field | null>(null);
function openDialog(field: Field | null): void {
  notice.value = "";
  editing.value = field;
  dialogOpen.value = true;
}

const addButton = ref<InstanceType<typeof Button> | null>(null);
function focusAdd(): void {
  const el: unknown = addButton.value?.$el;
  if (el instanceof HTMLElement) el.focus();
}
const removeTarget = ref<Field | null>(null);
const removeError = ref("");
const removeOpen = computed({
  get: () => removeTarget.value !== null,
  set: (open) => {
    if (!open) removeTarget.value = null;
  },
});
function askRemove(field: Field): void {
  notice.value = "";
  removeError.value = "";
  removeTarget.value = field;
}
async function confirmRemove(): Promise<void> {
  const target = removeTarget.value;
  if (target === null) return;
  removeError.value = "";
  try {
    await archive.mutateAsync({ path: path(target) });
    removeTarget.value = null;
    await done(`"${target.name}" removed.`);
  } catch (e) {
    removeError.value = fieldErrorMessage(e, "Could not remove the field.");
  }
}
/** The row of a removed field is gone, so its button cannot take the focus back: Add field does. */
function restoreFocus(event: Event): void {
  if (!notice.value.endsWith("removed.")) return;
  event.preventDefault();
  focusAdd();
}
async function restoreField(field: Field): Promise<void> {
  await run(async () => {
    await restore.mutateAsync({ path: path(field) });
    return `"${field.name}" restored.`;
  });
  await nextTick();
  focusAdd();
}
</script>

<template>
  <SettingsSection
    title="Annotation fields"
    :count="fields.data.value ? active.length : undefined"
    data-testid="score-fields"
  >
    <template #actions>
      <Button
        v-if="canConfigure"
        ref="addButton"
        size="xs"
        data-testid="score-field-add"
        @click="openDialog(null)"
        ><Plus />Add field</Button
      >
    </template>

    <p class="border-b border-border px-3.5 py-2 text-sm text-muted-foreground">
      What people can fill on a turn, in this order. Removing a field hides it
      from new annotations. Its past values stay, and you can add it back.
      <span v-if="!canConfigure" data-testid="score-fields-readonly">{{
        OWNER_OR_ADMIN_ONLY
      }}</span>
    </p>
    <p
      role="status"
      :class="
        notice && 'border-b border-border px-3.5 py-2 text-sm text-success'
      "
      data-testid="score-fields-notice"
    >
      {{ notice }}
    </p>
    <p
      v-if="failure"
      role="alert"
      class="border-b border-border px-3.5 py-2 text-sm text-destructive"
      data-testid="score-fields-error"
    >
      {{ failure }}
    </p>

    <QueryState
      :pending="fields.isPending.value"
      :error="fields.error.value"
      @retry="fields.refetch()"
    >
      <template #loading>
        <div class="flex flex-col gap-2 px-3.5 py-3" aria-busy="true">
          <span class="sr-only">Loading…</span>
          <Skeleton v-for="n in 4" :key="n" class="h-12 w-full" />
        </div>
      </template>
      <p
        v-if="active.length === 0"
        class="border-b border-border px-3.5 py-6 text-sm text-muted-foreground"
        data-testid="score-fields-empty"
      >
        No annotation field.<template v-if="canConfigure">
          Add one so that people can annotate turns.</template
        >
      </p>
      <ul
        v-else
        ref="list"
        class="divide-y divide-border border-b border-border"
      >
        <li
          v-for="(f, i) in active"
          :key="f.id"
          class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-3.5 py-2.5"
          :data-field="f.name"
          :data-field-id="f.id"
          data-testid="score-field-row"
        >
          <div class="min-w-0 flex-1 basis-64">
            <p class="text-sm font-medium break-words">{{ f.name }}</p>
            <p class="text-[13px] break-words text-muted-foreground">
              <span data-testid="score-field-applies-to"
                >Applies to: {{ APPLIES_TO_LABELS[f.appliesTo] }}</span
              >
              · {{ VALUE_TYPE_LABELS[f.valueType] }} ·
              {{ f.description || "No description" }}
              <template v-if="!canConfigure && !f.annotatable">
                · Hidden when annotating</template
              >
            </p>
          </div>
          <div v-if="canConfigure" class="flex flex-wrap items-center gap-2">
            <label class="flex items-center gap-1.5 text-[13px]">
              <Switch
                :model-value="f.annotatable"
                :aria-label="`Show ${f.name} when annotating`"
                data-testid="score-field-annotatable"
                @update:model-value="setAnnotatable(f, $event)"
              />
              <span aria-hidden="true">When annotating</span>
            </label>
            <Button
              variant="outline"
              size="icon-sm"
              :disabled="i === 0 || busy"
              :aria-label="`Move ${f.name} up`"
              data-testid="score-field-up"
              @click="move(i, -1)"
              ><ArrowUp
            /></Button>
            <Button
              variant="outline"
              size="icon-sm"
              :disabled="i === active.length - 1 || busy"
              :aria-label="`Move ${f.name} down`"
              data-testid="score-field-down"
              @click="move(i, 1)"
              ><ArrowDown
            /></Button>
            <Button
              variant="outline"
              size="sm"
              :aria-label="`Edit the description of ${f.name}`"
              data-testid="score-field-edit"
              @click="openDialog(f)"
              >Edit</Button
            >
            <Button
              variant="outline"
              size="sm"
              :aria-label="`Remove ${f.name}`"
              data-testid="score-field-remove"
              @click="askRemove(f)"
              >Remove</Button
            >
          </div>
        </li>
      </ul>
      <template v-if="removed.length > 0">
        <h3
          class="border-b border-border px-3.5 py-1.5 text-xs font-medium text-muted-foreground"
        >
          Removed fields
        </h3>
        <ul class="divide-y divide-border border-b border-border">
          <li
            v-for="f in removed"
            :key="f.id"
            class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-3.5 py-2.5"
            :data-field="f.name"
            data-testid="score-field-removed"
          >
            <p class="min-w-0 text-sm break-words text-muted-foreground">
              <span class="font-medium">{{ f.name }}</span> ·
              {{ VALUE_TYPE_LABELS[f.valueType] }}
            </p>
            <Button
              v-if="canConfigure"
              variant="outline"
              size="sm"
              :disabled="busy"
              :aria-label="`Restore ${f.name}`"
              data-testid="score-field-restore"
              @click="restoreField(f)"
              >Restore</Button
            >
          </li>
        </ul>
      </template>
    </QueryState>

    <AnnotationFieldDialog
      v-model:open="dialogOpen"
      :project-id="projectId"
      :field="editing"
      @saved="done"
    />
    <ConfirmDialog
      v-model:open="removeOpen"
      :title="`Remove &quot;${removeTarget?.name ?? ''}&quot;?`"
      description="The field is not offered to new annotations. Its past values stay, and you can restore it."
      confirm-label="Remove"
      :loading="archive.isPending.value"
      testid="score-field-remove"
      @confirm="confirmRemove"
      @close-auto-focus="restoreFocus"
    >
      <p v-if="removeError" role="alert" class="text-destructive">
        {{ removeError }}
      </p>
    </ConfirmDialog>
  </SettingsSection>
</template>
