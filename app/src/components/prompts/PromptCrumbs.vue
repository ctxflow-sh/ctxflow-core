<script setup lang="ts">
/** Where a page of a prompt stands: Prompts, the prompt, and the part of it on screen. The slot holds its actions. */
import { RouterLink } from "vue-router";
import { Badge } from "@/components/ui/badge";
import { useEnvPathOf } from "@/composables/useEnvPathOf";

defineProps<{
  promptId: string;
  name: string;
  archived: boolean;
  /** The part of the prompt on screen; without it the prompt itself is. */
  part?: string;
}>();

const pathOf = useEnvPathOf();
const link =
  "rounded-sm text-primary underline-offset-4 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50";
</script>

<template>
  <div
    class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b border-border px-4 py-2 text-sm"
  >
    <div class="flex min-w-0 flex-wrap items-center gap-2">
      <nav aria-label="Breadcrumb" class="min-w-0">
        <ol
          class="flex flex-wrap items-center gap-x-2 [overflow-wrap:anywhere]"
        >
          <li>
            <RouterLink
              :to="pathOf('prompts')"
              :class="link"
              data-testid="prompt-back"
              >Prompts</RouterLink
            >
          </li>
          <li aria-hidden="true" class="text-muted-foreground">/</li>
          <li
            v-if="part === undefined"
            aria-current="page"
            class="font-semibold"
          >
            {{ name }}
          </li>
          <template v-else>
            <li>
              <RouterLink
                :to="pathOf(`prompts/${encodeURIComponent(promptId)}`)"
                :class="link"
                data-testid="prompt-crumb"
                >{{ name }}</RouterLink
              >
            </li>
            <li aria-hidden="true" class="text-muted-foreground">/</li>
            <li aria-current="page" class="font-semibold">{{ part }}</li>
          </template>
        </ol>
      </nav>
      <Badge v-if="archived" variant="outline" data-testid="prompt-archived-tag"
        >Archived</Badge
      >
    </div>
    <div class="flex flex-wrap items-center gap-2"><slot /></div>
  </div>
</template>
