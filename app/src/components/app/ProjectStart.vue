<script setup lang="ts">
/**
 * Getting started of a project: create a key, send traces, see data. Each step reads its state from
 * the environments (active keys, last event), so it ticks itself. The page hides it once data
 * arrives.
 */
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { ArrowRight, Check } from "@lucide/vue";
import { environmentKeysPath, environmentPath } from "@/lib/nav";
import type { EnvironmentsRowBody as EnvironmentRow } from "@/generated/api/types.gen";

const props = defineProps<{
  projectId: string;
  environments: readonly EnvironmentRow[];
}>();
const emit = defineEmits<{ "create-key": [] }>();

const hasKey = computed(() =>
  props.environments.some((e) => e.status.activeKeys > 0),
);
const withData = computed(() =>
  props.environments.find((e) => e.status.lastEventAt !== null),
);
const firstWithKey = computed(() =>
  props.environments.find((e) => e.status.activeKeys > 0),
);
</script>

<template>
  <ol
    class="grid divide-y divide-border border-b border-border sm:grid-cols-3 sm:divide-x sm:divide-y-0"
    aria-label="Getting started"
    data-testid="project-start"
  >
    <li>
      <button
        type="button"
        class="flex h-full w-full items-start gap-3 px-3.5 py-2 text-left transition-colors hover:bg-muted/60 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
        data-testid="project-start-key"
        @click="emit('create-key')"
      >
        <span
          class="mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-full border text-[11px] font-medium"
          :class="
            hasKey
              ? 'border-primary bg-primary text-primary-foreground'
              : 'border-primary text-primary'
          "
          aria-hidden="true"
        >
          <Check v-if="hasKey" class="size-3" />
          <template v-else>1</template>
        </span>
        <span class="flex flex-col gap-0.5">
          <span class="text-sm font-medium"
            >Create an API key<span class="sr-only">{{
              hasKey ? " (done)" : ""
            }}</span></span
          >
          <span class="text-[13px] text-muted-foreground"
            >One per environment. Pick it below.</span
          >
        </span>
      </button>
    </li>
    <li class="flex items-start gap-3 px-3.5 py-2">
      <span
        class="mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-full border text-[11px] font-medium"
        :class="
          withData
            ? 'border-primary bg-primary text-primary-foreground'
            : hasKey
              ? 'border-primary text-primary'
              : 'border-border text-muted-foreground'
        "
        aria-hidden="true"
      >
        <Check v-if="withData" class="size-3" />
        <template v-else>2</template>
      </span>
      <span class="flex min-w-0 flex-col gap-0.5">
        <span class="text-sm font-medium">Send traces</span>
        <span class="text-[13px] text-muted-foreground">
          To the OTLP endpoint above, with the key.
          <RouterLink
            v-if="firstWithKey"
            :to="environmentKeysPath(projectId, firstWithKey.id)"
            class="text-primary underline-offset-4 hover:underline"
            >Setup snippets</RouterLink
          >
        </span>
      </span>
    </li>
    <li class="flex items-start gap-3 px-3.5 py-2">
      <span
        class="mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-full border border-border text-[11px] font-medium text-muted-foreground"
        aria-hidden="true"
        >3</span
      >
      <span class="flex flex-col gap-0.5">
        <span class="text-sm font-medium">See your data</span>
        <span class="text-[13px] text-muted-foreground">
          <RouterLink
            v-if="withData"
            :to="environmentPath(projectId, withData.id)"
            class="inline-flex items-center gap-1 text-primary underline-offset-4 hover:underline"
            >Open {{ withData.name }} <ArrowRight class="size-3"
          /></RouterLink>
          <template v-else>The first traces show up within a minute.</template>
        </span>
      </span>
    </li>
  </ol>
</template>
