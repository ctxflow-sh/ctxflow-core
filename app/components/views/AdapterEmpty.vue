<script setup lang="ts">
/** An environment with no adapters: what they are for and where to start. */
import { ArrowUpRight, Plus, Unplug } from "@lucide/vue";
import { Button } from "@/components/ui/button";

defineProps<{ canManage: boolean; busy?: boolean }>();
defineEmits<{ create: [] }>();
</script>

<template>
  <div
    class="flex flex-col items-start gap-3 rounded-lg border border-dashed border-border p-5"
    data-testid="state-empty"
  >
    <span class="grid size-9 place-items-center rounded-full bg-accent">
      <Unplug class="size-4 text-accent-foreground" aria-hidden="true" />
    </span>
    <div>
      <p class="text-sm font-medium">No adapters in this environment yet</p>
      <p class="mt-1 max-w-md text-[13px] text-muted-foreground">
        An adapter tells an observer how to read an index or a source of
        documents, so ctxflow can tell if the context an agent used was still
        current. Without one, the lineage views show "unknown".
      </p>
    </div>
    <div class="flex flex-wrap gap-2">
      <Button
        v-if="canManage"
        size="sm"
        type="button"
        data-testid="empty-new-adapter"
        :disabled="busy"
        @click="$emit('create')"
        ><Plus /> New adapter</Button
      >
      <Button variant="outline" size="sm" as-child>
        <NuxtLink to="/docs/quickstart#observers" data-testid="empty-docs-link"
          >Read about observers <ArrowUpRight
        /></NuxtLink>
      </Button>
    </div>
  </div>
</template>
