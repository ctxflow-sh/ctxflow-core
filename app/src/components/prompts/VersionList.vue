<script setup lang="ts">
/** The versions of a prompt, newest first, with what each one has live in the environment. */
import { RouterLink, useRoute } from "vue-router";
import ListStates from "@/components/prompts/ListStates.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import type { CursorList } from "@/composables/useCursorList";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { usePersonName } from "@/composables/usePersonName";
import { formatDate } from "@/lib/format";
import { shareOf } from "@/lib/prompts";
import type {
  PromptsLiveBody as Live,
  PromptsVersionBody as Version,
} from "@/generated/api/types.gen";

const props = defineProps<{
  promptId: string;
  promptName: string;
  versions: CursorList<Version>;
  live: Live | undefined;
  environment: string;
  /** The version the text in the editor started from. */
  base: number | undefined;
  /** How many versions the prompt has. */
  latest: number;
  /** Why this person cannot publish; empty when they can. */
  reason: string;
  /** Nothing can be published now, for a reason the page gives in the element `prompt-reason`. */
  archived: boolean;
  canPublish: boolean;
}>();
defineEmits<{ use: [version: Version]; publish: [version: number] }>();

const pathOf = useEnvPathOf();
const person = usePersonName();
const route = useRoute();
/** The conversations that used a version, in the range of this page. */
const conversationsOf = (version: number) => {
  const { range, from, to } = route.query;
  return {
    path: pathOf("conversations"),
    query: {
      range,
      from,
      to,
      prompt: props.promptName,
      promptVersion: String(version),
    },
  };
};
const describedBy = (): string | undefined => {
  if (props.reason) return `blocked-${props.promptId}`;
  return props.archived ? "prompt-reason" : undefined;
};
const compare = () =>
  pathOf(`prompts/${encodeURIComponent(props.promptId)}/changes`);
</script>

<template>
  <section aria-label="Versions" data-testid="prompt-versions">
    <PanelHeader title="Versions" :count="latest">
      <RouterLink
        v-if="latest > 1"
        :to="compare()"
        class="rounded-sm text-sm text-primary underline-offset-4 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50"
        data-testid="prompt-compare"
        >Compare</RouterLink
      >
    </PanelHeader>
    <p
      v-if="reason"
      :id="`blocked-${promptId}`"
      class="border-b border-border px-4 py-2 text-sm text-muted-foreground"
      data-testid="prompt-publish-blocked"
    >
      {{ reason }}
    </p>
    <ListStates
      v-bind="{
        loading: versions.loading.value,
        failed: versions.failed.value,
        count: versions.items.value.length,
        hasMore: versions.hasMore.value,
        loadingMore: versions.loadingMore.value,
      }"
      what="the versions"
      empty="This prompt has no version."
      more="Load older versions"
      testid="prompt-versions"
      @retry="versions.retry()"
      @more="versions.fetchMore()"
    >
      <ul class="divide-y divide-border border-b border-border">
        <li
          v-for="v in versions.items.value"
          :key="v.id"
          class="flex flex-wrap items-center gap-x-3 gap-y-1.5 px-4 py-2.5"
          :class="v.version === base && 'bg-accent/40'"
          data-testid="prompt-version-row"
          :data-version="v.version"
        >
          <b class="w-10 shrink-0 font-mono text-[13px]">v{{ v.version }}</b>
          <div class="min-w-0 flex-1 basis-32">
            <p class="text-sm [overflow-wrap:anywhere]">
              <span v-if="v.note">{{ v.note }}</span>
              <span v-else class="text-muted-foreground">No note</span>
            </p>
            <p class="text-xs text-muted-foreground">
              {{ person(v.createdBy) }}, {{ formatDate(v.createdAt) }}
            </p>
            <div class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1">
              <Badge
                v-if="shareOf(live, v.version) > 0"
                variant="outline"
                class="border-success text-success"
                data-testid="prompt-version-share"
                >{{ shareOf(live, v.version) }}% live</Badge
              >
              <RouterLink
                :to="conversationsOf(v.version)"
                class="rounded-sm text-xs text-primary underline-offset-4 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50"
                :aria-label="`Conversations that used v${v.version}`"
                data-testid="prompt-version-conversations"
                >Conversations</RouterLink
              >
            </div>
          </div>
          <div class="ml-auto flex flex-wrap items-center gap-2">
            <Button
              variant="ghost"
              size="sm"
              :aria-label="`Write a new version from v${v.version}`"
              data-testid="prompt-version-use"
              @click="$emit('use', v)"
              >Use text</Button
            >
            <Button
              v-if="shareOf(live, v.version) < 100"
              variant="outline"
              size="sm"
              :disabled="!canPublish || archived"
              :aria-label="`Publish v${v.version} to ${environment}`"
              :aria-describedby="describedBy()"
              data-testid="prompt-version-publish"
              @click="$emit('publish', v.version)"
              >Publish</Button
            >
          </div>
        </li>
      </ul>
    </ListStates>
  </section>
</template>
