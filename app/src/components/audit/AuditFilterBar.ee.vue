<!-- SPDX-License-Identifier: LicenseRef-ctxflow-SUL -->
<script setup lang="ts">
/** The filters of the audit log: period, who, what, project and item. */
import { useQuery } from "@tanstack/vue-query";
import { useDebounceFn } from "@vueuse/core";
import { computed, ref, watch } from "vue";
import ChipGroup from "@/components/views/ChipGroup.vue";
import SelectField from "@/components/views/SelectField.vue";
import Toolbar from "@/components/views/Toolbar.vue";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  AUDIT_PERIODS,
  type AuditFilters,
} from "@/composables/useAuditFilters.ee";
import { useFullOrganization } from "@/composables/useFullOrganization";
import {
  listProjectsOptions,
  listServiceKeysOptions,
} from "@/generated/api/@tanstack/vue-query.gen";
import { AUDIT_GROUPS } from "@/lib/audit.ee";

const props = defineProps<{ filters: AuditFilters }>();

const organization = useFullOrganization();
const serviceKeys = useQuery(listServiceKeysOptions());
const projects = useQuery(listProjectsOptions());

const whoOptions = computed(() => [
  { value: "", label: "Anyone", testid: "audit-filter-who-any" },
  ...(organization.data.value?.members ?? []).map((m) => ({
    value: m.userId,
    label: m.user.email,
    testid: `audit-filter-who-${m.userId}`,
  })),
  ...(serviceKeys.data.value ?? []).map((k) => ({
    value: k.id,
    label: `${k.name} (service key)`,
    testid: `audit-filter-who-${k.id}`,
  })),
]);
const whatOptions = [
  { value: "", label: "All changes" },
  ...AUDIT_GROUPS.map((g) => ({ value: g.id, label: g.label })),
];
const projectOptions = computed(() => [
  { value: "", label: "All" },
  ...(projects.data.value ?? []).map((p) => ({ value: p.id, label: p.name })),
]);

const who = computed({
  get: () => props.filters.who.value,
  set: (v: string) => props.filters.set({ who: v }),
});
const what = computed({
  get: () => props.filters.what.value,
  set: (v: string) => props.filters.set({ what: v }),
});
const project = computed({
  get: () => props.filters.project.value,
  set: (v: string) => props.filters.set({ project: v }),
});

/** The item as typed: the URL follows when the typing pauses. */
const item = ref(props.filters.item.value);
watch(props.filters.item, (v) => (item.value = v));
const writeItem = useDebounceFn(
  () => props.filters.set({ item: item.value.trim() }),
  300,
);
</script>

<template>
  <Toolbar>
    <template #filters="{ inSheet }">
      <ChipGroup
        :options="AUDIT_PERIODS"
        :current="filters.period.value.id"
        label="Period"
        testid="audit-filter-period"
        item-testid="audit-filter-period-"
        :wrap="inSheet"
        @select="(id) => filters.set({ period: id })"
      />
      <template v-if="filters.period.value.id === 'custom'">
        <Input
          size="sm"
          type="date"
          class="w-36"
          aria-label="From"
          data-testid="audit-filter-period-from"
          :max="filters.toDay.value || undefined"
          :model-value="filters.fromDay.value"
          @update:model-value="(v) => filters.set({ from: String(v) })"
        />
        <Input
          size="sm"
          type="date"
          class="w-36"
          aria-label="To"
          data-testid="audit-filter-period-to"
          :min="filters.fromDay.value || undefined"
          :model-value="filters.toDay.value"
          @update:model-value="(v) => filters.set({ to: String(v) })"
        />
      </template>
      <SelectField
        v-model="who"
        label="Who"
        :options="whoOptions"
        :stacked="inSheet"
        testid="audit-filter-who"
      />
      <SelectField
        v-model="what"
        label="What"
        :options="whatOptions"
        :stacked="inSheet"
        testid="audit-filter-what"
      />
      <SelectField
        v-model="project"
        label="Project"
        :options="projectOptions"
        :stacked="inSheet"
        testid="audit-filter-project"
      />
      <div class="flex shrink-0 items-center gap-1.5">
        <Label
          for="audit-item"
          class="text-xs font-normal text-muted-foreground"
          >Item</Label
        >
        <Input
          id="audit-item"
          v-model="item"
          size="sm"
          class="w-40 font-mono text-xs"
          placeholder="Name or id"
          maxlength="256"
          data-testid="audit-filter-item"
          @update:model-value="writeItem"
        />
      </div>
    </template>
  </Toolbar>
</template>
