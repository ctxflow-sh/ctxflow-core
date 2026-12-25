<script setup lang="ts">
/**
 * The prompt filter of the conversations list: the Prompt button and, for a chosen prompt, the Version one.
 */
import { computed } from "vue";
import PipelineFacetPicker from "@/components/views/PipelineFacetPicker.vue";
import type { ConversationFilters } from "@/components/views/types";
import { useProjectPrompts } from "@/composables/usePromptLists";

const props = defineProps<{ projectId: string }>();
const filters = defineModel<ConversationFilters>({ required: true });

const prompts = useProjectPrompts(props.projectId);
const byName = (name: string) =>
  prompts.data.value?.find((p) => p.name === name);
const names = computed(() => (prompts.data.value ?? []).map((p) => p.name));
const nameLabel = (name: string): string =>
  byName(name)?.archivedAt ? `${name} (archived)` : name;
/** The versions of the chosen prompt, newest first; none for a name the project has no prompt for. */
const versions = computed(() => {
  const latest = byName(filters.value.prompt)?.latestVersion ?? 0;
  return Array.from({ length: latest }, (_, i) => String(latest - i));
});

/** A version belongs to its prompt: another prompt drops it. */
function pickPrompt(name: string): void {
  if (name === filters.value.prompt) return;
  filters.value.prompt = name;
  filters.value.promptVersion = null;
}
function pickVersion(version: string): void {
  filters.value.promptVersion = version === "" ? null : Number(version);
}
</script>

<template>
  <div class="flex shrink-0 flex-wrap items-center gap-2">
    <PipelineFacetPicker
      label="Prompt"
      any-label="Any prompt"
      testid="filter-prompt"
      :values="names"
      :label-of="nameLabel"
      :current="filters.prompt"
      :failure="
        prompts.isError.value ? 'Could not load the prompts.' : undefined
      "
      @pick="pickPrompt"
      @retry="prompts.refetch()"
    />
    <PipelineFacetPicker
      v-if="versions.length > 0"
      label="Version"
      any-label="Any version"
      testid="filter-prompt-version"
      :values="versions"
      :label-of="(v) => `v${v}`"
      :current="filters.promptVersion?.toString() ?? ''"
      @pick="pickVersion"
    />
  </div>
</template>
