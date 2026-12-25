<script setup lang="ts">
/**
 * The API keys of a project in one section: a selector of the environment (tabs, or a select past
 * four environments) and the keys of the one picked, with Create key. The picked environment is a
 * model so the page can keep it in the URL (`?env=<slug>`).
 */
import { computed } from "vue";
import ApiKeys from "@/components/app/ApiKeys.vue";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import type { EnvironmentsRowBody as EnvironmentRow } from "@/generated/api/types.gen";

/** Past this many environments the tabs no longer fit: a select picks the environment. */
const MAX_TABS = 4;

const props = defineProps<{
  projectId: string;
  environments: readonly EnvironmentRow[];
}>();
const selected = defineModel<string>({ required: true });
const emit = defineEmits<{ changed: [] }>();

const useSelect = computed(() => props.environments.length > MAX_TABS);
const keysLabel = (n: number): string => `${n} ${n === 1 ? "key" : "keys"}`;
</script>

<template>
  <Panel id="api-keys" class="scroll-mt-20" data-testid="project-keys">
    <template #header>
      <PanelHeader title="API keys" />
      <p
        class="border-b border-border px-3.5 py-2 text-xs text-muted-foreground"
      >
        A key sends data to one environment and downloads its live prompts.
      </p>
    </template>
    <Tabs v-model="selected" class="gap-0">
      <div class="flex min-h-10 items-center border-b border-border px-3">
        <div
          class="flex w-full items-center gap-2"
          :class="useSelect ? '' : 'sm:hidden'"
        >
          <span id="keys-env-label" class="text-sm text-muted-foreground"
            >Environment</span
          >
          <Select v-model="selected">
            <SelectTrigger
              size="sm"
              class="w-full sm:w-64"
              aria-labelledby="keys-env-label"
              data-testid="keys-env-select"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem
                v-for="env in environments"
                :key="env.id"
                :value="env.slug"
                >{{ env.name }} ·
                {{ keysLabel(env.status.activeKeys) }}</SelectItem
              >
            </SelectContent>
          </Select>
        </div>
        <div
          class="min-w-0 flex-1 overflow-x-auto pb-1"
          :class="useSelect ? 'hidden' : 'hidden sm:block'"
        >
          <TabsList variant="underline" aria-label="Environment of the keys">
            <TabsTrigger
              v-for="env in environments"
              :key="env.id"
              :value="env.slug"
              :aria-label="`${env.name}, ${keysLabel(env.status.activeKeys)}`"
              :data-testid="`keys-tab-${env.slug}`"
            >
              {{ env.name }}
              <span
                class="font-mono text-xs text-muted-foreground tabular-nums"
                aria-hidden="true"
                >{{ env.status.activeKeys }}</span
              >
            </TabsTrigger>
          </TabsList>
        </div>
      </div>
      <TabsContent v-for="env in environments" :key="env.id" :value="env.slug">
        <ApiKeys
          :project-id="projectId"
          :environment-id="env.id"
          :slug="env.slug"
          :environment-name="env.name"
          embedded
          @changed="emit('changed')"
        />
      </TabsContent>
    </Tabs>
  </Panel>
</template>
