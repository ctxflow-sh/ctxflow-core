<script setup lang="ts">
/** Judge prompts of a project: each judge with the prompt it uses; an owner or an admin edits them and adds judges. */
import { Plus } from "@lucide/vue";
import { useQuery } from "@tanstack/vue-query";
import { nextTick, ref, watch } from "vue";
import { useRoute } from "vue-router";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import JudgeDialog from "@/components/app/JudgeDialog.vue";
import JudgePromptEditor from "@/components/app/JudgePromptEditor.vue";
import QueryState from "@/components/app/QueryState.vue";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import SettingsSection from "@/components/views/SettingsSection.vue";
import { useEvaluatorRights } from "@/composables/useEvaluatorRights";
import { useUnsavedChanges } from "@/composables/useUnsavedChanges";
import { OWNER_OR_ADMIN_ONLY } from "@/lib/account-data";
import { judgeField, promptName } from "@/lib/judges";
import { listEvaluatorsOptions } from "@/generated/api/@tanstack/vue-query.gen";

const props = defineProps<{ projectId: string }>();

const { canConfigure } = useEvaluatorRights();
const judges = useQuery(
  listEvaluatorsOptions({ path: { projectId: props.projectId } }),
);
const openId = ref("");
const { dirty, asking, confirm, answer } = useUnsavedChanges();
/** Opens or closes the editor of a judge; unsaved text is asked about first. */
async function toggle(id: string): Promise<void> {
  if (await confirm()) openId.value = openId.value === id ? "" : id;
}
const notice = ref("");
const dialogOpen = ref(false);

// A link to `#judge-prompts` lands here once the list is on screen.
const route = useRoute();
const anchor = ref<HTMLElement | null>(null);
watch(
  () => judges.data.value !== undefined,
  async (loaded) => {
    if (!loaded || route.hash !== "#judge-prompts") return;
    await nextTick();
    anchor.value?.scrollIntoView({ block: "start" });
    anchor.value?.focus({ preventScroll: true });
  },
  { immediate: true },
);
</script>

<template>
  <div id="judge-prompts" ref="anchor" tabindex="-1" class="outline-none">
    <SettingsSection
      title="Judge prompts"
      :count="judges.data.value?.length"
      data-testid="judge-prompts"
    >
      <template #actions>
        <Button
          v-if="canConfigure"
          size="xs"
          data-testid="judge-add"
          @click="
            notice = '';
            dialogOpen = true;
          "
          ><Plus />Add judge</Button
        >
      </template>

      <p
        class="border-b border-border px-3.5 py-2 text-sm text-muted-foreground"
      >
        A judge is a prompt that a model follows to fill one field. Each score
        keeps the exact prompt it was made with.
        <span v-if="!canConfigure" data-testid="judge-prompts-readonly">{{
          OWNER_OR_ADMIN_ONLY
        }}</span>
      </p>
      <p
        role="status"
        :class="
          notice && 'border-b border-border px-3.5 py-2 text-sm text-success'
        "
        data-testid="judge-prompts-notice"
      >
        {{ notice }}
      </p>

      <QueryState
        :pending="judges.isPending.value"
        :error="judges.error.value"
        @retry="judges.refetch()"
      >
        <template #loading>
          <div class="flex flex-col gap-2 px-3.5 py-3" aria-busy="true">
            <span class="sr-only">Loading…</span>
            <Skeleton v-for="n in 2" :key="n" class="h-12 w-full" />
          </div>
        </template>
        <ul class="divide-y divide-border border-b border-border">
          <li
            v-for="j in judges.data.value"
            :key="j.id"
            data-testid="judge-prompt-row"
            :data-judge="j.name"
          >
            <div
              class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-3.5 py-2.5"
            >
              <div class="min-w-0 flex-1 basis-64">
                <p class="text-sm font-medium [overflow-wrap:anywhere]">
                  {{ j.name }}
                </p>
                <p
                  class="text-[13px] [overflow-wrap:anywhere] text-muted-foreground"
                >
                  Fills {{ judgeField(j) }} · {{ promptName(j) }}
                  <template v-if="j.fieldArchived">
                    · Cannot run: its field was removed</template
                  >
                </p>
              </div>
              <Button
                variant="outline"
                size="sm"
                :aria-expanded="openId === j.id"
                :aria-label="`${openId === j.id ? 'Close' : canConfigure ? 'Edit' : 'See'} the prompt of ${j.name}`"
                data-testid="judge-prompt-open"
                @click="toggle(j.id)"
                >{{
                  openId === j.id ? "Close" : canConfigure ? "Edit" : "See"
                }}</Button
              >
            </div>
            <JudgePromptEditor
              v-if="openId === j.id"
              :project-id="projectId"
              :judge="j"
              :can-configure="canConfigure"
              @dirty="dirty = $event"
            />
          </li>
        </ul>
      </QueryState>

      <ConfirmDialog
        :open="asking"
        title="Discard the unsaved prompt?"
        description="The text you wrote is not saved."
        confirm-label="Discard"
        testid="judge-prompt-discard"
        @update:open="$event || answer(false)"
        @confirm="answer(true)"
      />
      <JudgeDialog
        v-model:open="dialogOpen"
        :project-id="projectId"
        @saved="notice = $event"
      />
    </SettingsSection>
  </div>
</template>
