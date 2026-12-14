<script setup lang="ts">
/**
 * The API keys of a project in one section: a selector of the environment (tabs, or a select past
 * four environments) and the keys of the one picked, with Create key. The picked environment is a
 * model so the page can keep it in the URL (`?env=<slug>`).
 */
import { computed } from "vue";
import ApiKeys from "@/components/app/ApiKeys.vue";
import { Badge } from "@/components/ui/badge";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import type { EnvironmentRow } from "#shared/environment-status";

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
  <section
    id="api-keys"
    class="flex scroll-mt-20 flex-col gap-3"
    aria-labelledby="api-keys-title"
    data-testid="project-keys"
  >
    <div class="flex flex-wrap items-center gap-3">
      <h2 id="api-keys-title" class="text-lg font-semibold tracking-[-0.01em]">
        API keys
      </h2>
      <p class="text-[13px] text-muted-foreground">
        A key sends traces to one environment.
      </p>
    </div>

    <Tabs
      v-model="selected"
      class="gap-0 rounded-xl border border-border bg-card"
    >
      <div class="border-b border-border px-3 pt-3 pb-2">
        <div
          class="flex items-center gap-2"
          :class="useSelect ? '' : 'sm:hidden'"
        >
          <span id="keys-env-label" class="text-sm text-muted-foreground"
            >Environment</span
          >
          <Select v-model="selected">
            <SelectTrigger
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
        <TabsList
          class="max-w-full overflow-x-auto"
          :class="useSelect ? 'hidden' : 'hidden sm:inline-flex'"
        >
          <TabsTrigger
            v-for="env in environments"
            :key="env.id"
            :value="env.slug"
            :aria-label="`${env.name}, ${keysLabel(env.status.activeKeys)}`"
            :data-testid="`keys-tab-${env.slug}`"
          >
            {{ env.name }}
            <Badge
              variant="soft"
              class="ml-1 h-4.5 min-w-4.5 px-1 tabular-nums"
              aria-hidden="true"
              >{{ env.status.activeKeys }}</Badge
            >
          </TabsTrigger>
        </TabsList>
      </div>
      <TabsContent
        v-for="env in environments"
        :key="env.id"
        :value="env.slug"
        class="p-4"
      >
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
  </section>
</template>
