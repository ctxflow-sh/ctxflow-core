<script setup lang="ts">
/** One prompt: the next version on the left; its versions and what the environment got on the right. */
import { useMutation } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import SuccessNotice from "@/components/app/SuccessNotice.vue";
import PromptCrumbs from "@/components/prompts/PromptCrumbs.vue";
import PromptDescriptionDialog from "@/components/prompts/PromptDescriptionDialog.vue";
import PublicationList from "@/components/prompts/PublicationList.vue";
import PublishDialog from "@/components/prompts/PublishDialog.vue";
import VersionEditor from "@/components/prompts/VersionEditor.vue";
import VersionList from "@/components/prompts/VersionList.vue";
import { Button } from "@/components/ui/button";
import {
  usePromptRollouts,
  usePromptVersions,
  useRereadPrompts,
} from "@/composables/usePromptLists";
import { usePromptRights } from "@/composables/usePromptRights";
import { useUnsavedChanges } from "@/composables/useUnsavedChanges";
import { errorMessage } from "@/lib/errors";
import { dismissNotice } from "@/lib/notice";
import { fieldText, liveIn } from "@/lib/prompts";
import {
  createPromptVersionMutation,
  updatePromptMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import type {
  PromptsPromptBody as Prompt,
  PromptsVersionBody as Version,
} from "@/generated/api/types.gen";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  environment: string;
  prompt: Prompt;
}>();

const path = { projectId: props.projectId, promptId: props.prompt.id };
const versions = usePromptVersions(path, 20);
const rollouts = usePromptRollouts({
  ...path,
  environmentId: props.environmentId,
});
const reread = useRereadPrompts(props.projectId);
const refresh = () => reread(props.prompt.id, props.environmentId);
const rights = usePromptRights();
const { canCreate, canPublish } = rights;

const archived = computed(() => props.prompt.archivedAt !== null);
const ARCHIVED =
  "This prompt is archived. Restore it to save versions or publish. What is live stays live.";
const saveBlocked = computed(
  () => rights.createReason.value || (archived.value ? ARCHIVED : ""),
);
const live = computed(() => liveIn(props.prompt, props.environmentId));

/** The version the text started from. */
const base = ref<Version | null>(null);
const text = ref("");
const note = ref("");
const changed = computed(
  () => base.value !== null && text.value !== fieldText(base.value.text),
);
const { dirty, asking, confirm, answer } = useUnsavedChanges();
watch([changed, note], () => {
  dirty.value = changed.value || note.value !== "";
});
/** How many times the text was started from a version. */
let starts = 0;
function startFrom(version: Version): void {
  starts++;
  base.value = version;
  text.value = fieldText(version.text);
  note.value = "";
}
watch(
  versions.items,
  ([newest]) => {
    if (base.value === null && newest !== undefined) startFrom(newest);
  },
  { immediate: true },
);
async function use(version: Version): Promise<void> {
  if (await confirm()) startFrom(version);
}

/**
 * The saved version becomes the start of the text. What was typed while it was on its way stays, and so does another
 * version picked meanwhile, the one the text already had included.
 */
function continueFrom(
  saved: Version,
  sent: { starts: number; text: string; note: string },
): void {
  if (starts !== sent.starts) return;
  base.value = saved;
  if (text.value === sent.text) text.value = fieldText(saved.text);
  if (note.value === sent.note) note.value = "";
}

/** What the last action did, until the next one. */
const notice = ref<{ title: string; detail?: string } | null>(null);
const failure = ref("");
function start(): void {
  notice.value = null;
  failure.value = "";
  dismissNotice();
}
async function done(title: string, detail?: string): Promise<void> {
  notice.value = { title, detail };
  await refresh();
}

const create = useMutation(createPromptVersionMutation());
const saveError = ref("");
async function save(): Promise<void> {
  start();
  saveError.value = "";
  const sent = { starts, text: text.value, note: note.value };
  try {
    const saved = await create.mutateAsync({
      path,
      body: { text: sent.text, note: sent.note },
    });
    continueFrom(saved, sent);
    await done(
      `v${saved.version} saved.`,
      "It is not published: publish it when you want your apps to get it.",
    );
  } catch (e) {
    saveError.value = errorMessage(e, "Could not save the version.");
    await refresh();
  }
}

const publishing = ref<number | null>(null);
function askPublish(version: number): void {
  start();
  publishing.value = version;
  // Someone may have published since the page was read: the dialog says what is live now.
  void refresh();
}

const update = useMutation(updatePromptMutation());
const archiveOpen = ref(false);
const archiving = ref(false);
/** The dialog stays while its request runs: the answer must have a place to be told. */
function setArchiveOpen(open: boolean): void {
  if (!archiving.value) archiveOpen.value = open;
}
async function setArchived(value: boolean): Promise<void> {
  start();
  archiving.value = true;
  try {
    await update.mutateAsync({ path, body: { archived: value } });
    await done(
      `Prompt "${props.prompt.name}" ${value ? "archived" : "restored"}.`,
    );
  } catch (e) {
    failure.value = errorMessage(
      e,
      `Could not ${value ? "archive" : "restore"} the prompt.`,
    );
  }
  archiving.value = false;
  archiveOpen.value = false;
}
const describeOpen = ref(false);
</script>

<template>
  <div class="flex min-w-0 flex-col">
    <div v-if="notice" class="sticky top-0 z-20 bg-background">
      <SuccessNotice
        :title="notice.title"
        :detail="notice.detail"
        testid="prompt-notice"
        @close="notice = null"
      />
    </div>
    <PromptCrumbs
      :prompt-id="prompt.id"
      :name="prompt.name"
      :archived="archived"
    >
      <Button
        variant="outline"
        size="sm"
        :disabled="!canCreate"
        :aria-describedby="saveBlocked ? 'prompt-reason' : undefined"
        data-testid="prompt-edit-description"
        @click="
          start();
          describeOpen = true;
        "
        >Edit description</Button
      >
      <Button
        variant="outline"
        size="sm"
        :disabled="!canCreate || update.isPending.value"
        :aria-describedby="saveBlocked ? 'prompt-reason' : undefined"
        :data-testid="archived ? 'prompt-restore' : 'prompt-archive'"
        @click="archived ? setArchived(false) : (archiveOpen = true)"
        >{{ archived ? "Restore" : "Archive" }}</Button
      >
    </PromptCrumbs>
    <p
      v-if="prompt.description"
      class="border-b border-border px-4 py-2 text-sm [overflow-wrap:anywhere] text-muted-foreground"
      data-testid="prompt-description"
    >
      {{ prompt.description }}
    </p>
    <p
      v-if="saveBlocked"
      id="prompt-reason"
      class="border-b border-border px-4 py-2 text-sm"
      :class="archived ? 'text-warning' : 'text-muted-foreground'"
      data-testid="prompt-reason"
    >
      {{ saveBlocked }}
    </p>
    <p
      v-if="failure"
      role="alert"
      class="border-b border-border px-4 py-2 text-sm text-destructive"
      data-testid="prompt-error"
    >
      {{ failure }}
    </p>

    <div class="grid min-w-0 lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
      <div class="min-w-0 lg:border-r lg:border-border">
        <VersionEditor
          v-model:text="text"
          v-model:note="note"
          :base="base?.version"
          :next="prompt.latestVersion + 1"
          :changed="changed"
          :saving="create.isPending.value"
          :error="saveError"
          :blocked="saveBlocked !== ''"
          @save="save"
        />
      </div>
      <div class="min-w-0">
        <VersionList
          :prompt-id="prompt.id"
          :prompt-name="prompt.name"
          :versions="versions"
          :live="live"
          :environment="environment"
          :base="base?.version"
          :latest="prompt.latestVersion"
          :reason="rights.publishReason.value"
          :archived="archived"
          :can-publish="canPublish"
          @use="use"
          @publish="askPublish"
        />
        <PublicationList :rollouts="rollouts" :environment="environment" />
      </div>
    </div>

    <PublishDialog
      v-model="publishing"
      :project-id="projectId"
      :environment-id="environmentId"
      :prompt-id="prompt.id"
      :environment="environment"
      @published="done(`v${$event} is live in ${environment}.`)"
      @failed="refresh"
    />
    <ConfirmDialog
      :open="archiveOpen"
      :title="`Archive ${prompt.name}?`"
      description="It leaves the list and takes no new version or publication until you restore it. What is live stays live: your apps keep getting it."
      confirm-label="Archive"
      confirm-variant="default"
      :loading="archiving"
      testid="prompt-archive"
      @update:open="setArchiveOpen"
      @confirm="setArchived(true)"
    />
    <ConfirmDialog
      :open="asking"
      title="Discard the unsaved text?"
      description="What you wrote for the new version is not saved."
      confirm-label="Discard"
      testid="prompt-discard"
      @update:open="$event || answer(false)"
      @confirm="answer(true)"
    />
    <PromptDescriptionDialog
      v-model:open="describeOpen"
      :project-id="projectId"
      :prompt-id="prompt.id"
      :current="prompt.description"
      @saved="done"
    />
  </div>
</template>
