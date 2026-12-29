<script setup lang="ts">
/** Two versions of a prompt compared. The address holds the pair (`?from=12&to=13`). */
import { useMediaQuery } from "@vueuse/core";
import { computed, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import PromptCrumbs from "@/components/prompts/PromptCrumbs.vue";
import TextDiff from "@/components/prompts/TextDiff.vue";
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import SelectField from "@/components/views/SelectField.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { usePromptVersions } from "@/composables/usePromptLists";
import { useQueryParam } from "@/composables/useQueryParam";
import { plural } from "@/lib/format";
import { liveIn } from "@/lib/prompts";
import { diffLines } from "@/lib/text-diff";
import type { PromptsPromptBody as Prompt } from "@/generated/api/types.gen";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  prompt: Prompt;
}>();

const route = useRoute();
const router = useRouter();
const param = useQueryParam();
const latest = computed(() => props.prompt.latestVersion);

/** The version the address names, when the prompt has it. */
function named(name: string): number | null {
  const n = Number(param(name));
  return Number.isInteger(n) && n >= 1 && n <= latest.value ? n : null;
}
const to = computed(() => named("to") ?? latest.value);
/** By default, what is live against the newest; with nothing older live, the version before. */
const from = computed(() => {
  const live = liveIn(props.prompt, props.environmentId)?.variants.find(
    (v) => v.version < to.value,
  );
  return named("from") ?? live?.version ?? Math.max(1, to.value - 1);
});
function pick(name: "from" | "to", value: string): void {
  void router.replace({
    query: {
      ...route.query,
      from: String(from.value),
      to: String(to.value),
      [name]: value,
    },
  });
}
const options = computed(() =>
  Array.from({ length: latest.value }, (_, i) => ({
    value: String(latest.value - i),
    label: `v${latest.value - i}`,
  })),
);

// The API has no read of one version: pages are read, newest first, until both are there.
const versions = usePromptVersions(
  { projectId: props.projectId, promptId: props.prompt.id },
  50,
);
const find = (n: number) => versions.items.value.find((v) => v.version === n);
const before = computed(() => find(from.value));
const after = computed(() => find(to.value));
watch(
  () => [
    before.value,
    after.value,
    versions.hasMore.value,
    versions.fetching.value,
    versions.failed.value,
  ],
  () => {
    const missing = before.value === undefined || after.value === undefined;
    // A request for more while the pages are read again would cancel that read.
    if (
      missing &&
      versions.hasMore.value &&
      !versions.fetching.value &&
      !versions.failed.value
    )
      versions.fetchMore();
  },
  { immediate: true },
);

/** A version that was asked for is not in the list and nothing more is coming. */
const unreadable = computed(
  () =>
    (before.value === undefined || after.value === undefined) &&
    !versions.fetching.value &&
    (versions.failed.value || !versions.hasMore.value),
);
const lines = computed(() =>
  before.value === undefined || after.value === undefined
    ? null
    : diffLines(before.value.text, after.value.text),
);
const summary = computed(() => {
  const count = (kind: string) =>
    lines.value?.filter((l) => l.kind === kind).length ?? 0;
  const added = count("added");
  const removed = count("removed");
  if (added + removed === 0)
    return before.value?.text === after.value?.text
      ? "The two versions have the same text."
      : "Only the line breaks of the two versions differ.";
  return `${plural(added, "line")} added, ${removed} removed`;
});

/** Two columns need room: a narrow screen keeps one. */
const wide = useMediaQuery("(min-width: 1024px)");
const split = ref(false);
</script>

<template>
  <div class="flex min-w-0 flex-col">
    <PromptCrumbs
      :prompt-id="prompt.id"
      :name="prompt.name"
      :archived="prompt.archivedAt !== null"
      :part="latest > 1 ? `v${from} → v${to}` : 'Changes'"
    />
    <PanelEmpty v-if="latest < 2" data-testid="prompt-diff-single">
      This prompt has one version: there is nothing to compare yet.
    </PanelEmpty>
    <template v-else>
      <div
        class="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-border px-4 py-2"
      >
        <SelectField
          :model-value="String(from)"
          :options="options"
          label="From"
          testid="prompt-diff-from"
          @update:model-value="pick('from', $event)"
        />
        <SelectField
          :model-value="String(to)"
          :options="options"
          label="To"
          testid="prompt-diff-to"
          @update:model-value="pick('to', $event)"
        />
        <div
          v-if="wide"
          class="ml-auto flex gap-1"
          role="group"
          aria-label="Layout"
        >
          <Button
            :variant="split ? 'ghost' : 'outline'"
            size="sm"
            :aria-pressed="!split"
            data-testid="prompt-diff-layout-inline"
            @click="split = false"
            >Inline</Button
          >
          <Button
            :variant="split ? 'outline' : 'ghost'"
            size="sm"
            :aria-pressed="split"
            data-testid="prompt-diff-layout-split"
            @click="split = true"
            >Side by side</Button
          >
        </div>
      </div>
      <ViewError
        v-if="unreadable"
        class="m-4"
        what="the versions"
        @retry="versions.retry()"
      />
      <div
        v-else-if="lines === null"
        class="flex flex-col gap-2 p-4"
        aria-busy="true"
        data-testid="prompt-diff-loading"
      >
        <Skeleton class="h-40 w-full" />
      </div>
      <template v-else>
        <div
          class="flex flex-wrap items-baseline gap-x-3 border-b border-border px-4 py-2"
        >
          <h2 class="text-sm font-semibold">What changed</h2>
          <p
            class="text-[13px] text-muted-foreground"
            role="status"
            data-testid="prompt-diff-summary"
          >
            {{ summary }}
          </p>
        </div>
        <TextDiff :lines="lines" :side-by-side="split && wide" />
      </template>
    </template>
  </div>
</template>
