<script setup lang="ts">
/**
 * Search and filters of the pipeline run list: a text search on the pipeline name and the run
 * id, pickers for pipeline, worker and step whose values come from the environment's data, an artifact
 * picker (kind and id), and one removable chip per active filter. It holds no state of its own beyond the
 * text being typed: every change goes out as the whole filter state.
 */
import { ref, computed, watch } from "vue";
import { Search, X } from "@lucide/vue";
import type { PipelineFacets } from "#shared/pipelines";
import type { PipelineFilterState } from "@/lib/pipeline-list";
import PipelineFacetPicker from "@/components/views/PipelineFacetPicker.vue";
import { Input } from "@/components/ui/input";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";

const props = defineProps<{
  /** The values the pickers offer; null while they are not read (the pickers are then empty). */
  facets: PipelineFacets | null;
}>();
const filters = defineModel<PipelineFilterState>({ required: true });

function set(patch: Partial<PipelineFilterState>): void {
  filters.value = { ...filters.value, ...patch };
}

/** What the search holds while typing; it applies on Enter or blur, not per keystroke. */
const draft = ref(filters.value.q);
watch(
  () => filters.value.q,
  (v) => (draft.value = v),
);
function applySearch(): void {
  const next = draft.value.trim();
  if (next !== filters.value.q) set({ q: next });
}

const artifactOpen = ref(false);
const artifactKind = ref(filters.value.artifactKind);
const artifactRef = ref(filters.value.artifactRef);
watch(artifactOpen, (isOpen) => {
  if (!isOpen) return;
  artifactKind.value = filters.value.artifactKind;
  artifactRef.value = filters.value.artifactRef;
});
const artifactReady = computed(
  () => artifactKind.value !== "" && artifactRef.value.trim() !== "",
);
function applyArtifact(): void {
  if (!artifactReady.value) return;
  set({
    artifactKind: artifactKind.value,
    artifactRef: artifactRef.value.trim(),
  });
  artifactOpen.value = false;
}
/** Kinds to pick: those of the data, and the one in use when the data lost it. */
const kinds = computed(() => {
  const found = props.facets?.artifactKinds ?? [];
  const current = filters.value.artifactKind;
  return current === "" || found.includes(current)
    ? found
    : [current, ...found];
});

const chips = computed(() => {
  const f = filters.value;
  return [
    f.name === "" ? null : { key: "name", label: `Pipeline: ${f.name}` },
    f.worker === "" ? null : { key: "worker", label: `Worker: ${f.worker}` },
    f.step === "" ? null : { key: "step", label: `Step: ${f.step}` },
    f.artifactKind === "" || f.artifactRef === ""
      ? null
      : {
          key: "artifact",
          label: `Artifact: ${f.artifactKind} ${f.artifactRef}`,
        },
  ].filter((c) => c !== null);
});
function remove(key: string): void {
  if (key === "artifact") set({ artifactKind: "", artifactRef: "" });
  else if (key === "name" || key === "worker" || key === "step") {
    set({ [key]: "" });
  }
}
const PILL =
  "rounded-full border px-3 py-1 text-sm outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50";
const BUTTON =
  "inline-flex h-8 items-center gap-1 rounded-md border border-border px-2.5 text-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50";
</script>

<template>
  <div class="flex flex-col gap-2" data-testid="pipeline-filters">
    <div class="flex flex-wrap items-center gap-2">
      <form
        role="search"
        class="relative min-w-0 flex-1 basis-56"
        @submit.prevent="applySearch"
      >
        <Search
          class="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground"
          aria-hidden="true"
        />
        <Input
          v-model="draft"
          type="search"
          aria-label="Search runs by pipeline name or run id"
          placeholder="Search runs"
          class="h-8 pl-8 text-sm"
          data-testid="pipeline-search"
          @blur="applySearch"
        />
      </form>
      <PipelineFacetPicker
        label="Pipeline"
        any-label="Any pipeline"
        :values="facets?.names ?? []"
        :current="filters.name"
        testid="pipeline-filter-name"
        @pick="(v) => set({ name: v })"
      />
      <PipelineFacetPicker
        label="Worker"
        any-label="Any worker"
        :values="facets?.workers ?? []"
        :current="filters.worker"
        testid="pipeline-filter-worker"
        @pick="(v) => set({ worker: v })"
      />
      <PipelineFacetPicker
        label="Step"
        any-label="Any step"
        :values="facets?.steps ?? []"
        :current="filters.step"
        testid="pipeline-filter-step"
        @pick="(v) => set({ step: v })"
      />
      <Popover v-model:open="artifactOpen">
        <PopoverTrigger as-child>
          <button
            type="button"
            :class="BUTTON"
            data-testid="pipeline-filter-artifact"
          >
            Artifact
          </button>
        </PopoverTrigger>
        <PopoverContent align="start" class="flex w-72 flex-col gap-3">
          <div class="flex flex-col gap-1.5">
            <span class="text-xs text-muted-foreground">Kind</span>
            <div class="flex flex-wrap gap-1.5">
              <button
                v-for="k in kinds"
                :key="k"
                type="button"
                :class="[
                  PILL,
                  artifactKind === k
                    ? 'border-primary bg-accent'
                    : 'border-border text-muted-foreground',
                ]"
                :aria-pressed="artifactKind === k"
                data-testid="pipeline-filter-artifact-kind"
                :data-value="k"
                @click="artifactKind = k"
              >
                {{ k }}
              </button>
            </div>
          </div>
          <label class="flex flex-col gap-1.5 text-xs text-muted-foreground">
            Id
            <Input
              v-model="artifactRef"
              class="h-9 font-mono text-[13px] text-foreground"
              data-testid="pipeline-filter-artifact-ref"
              @keydown.enter.prevent="applyArtifact"
            />
          </label>
          <button
            type="button"
            class="h-8 rounded-md bg-primary px-3 text-sm text-primary-foreground outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:opacity-50"
            :disabled="!artifactReady"
            data-testid="pipeline-filter-artifact-apply"
            @click="applyArtifact"
          >
            Apply
          </button>
        </PopoverContent>
      </Popover>
    </div>
    <div v-if="chips.length > 0" class="flex flex-wrap gap-2">
      <button
        v-for="c in chips"
        :key="c.key"
        type="button"
        class="inline-flex max-w-full items-center gap-1 rounded-md bg-secondary px-2.5 py-1 text-sm"
        :aria-label="`Remove filter ${c.label}`"
        :data-testid="`pipeline-filter-chip-${c.key}`"
        @click="remove(c.key)"
      >
        <span class="truncate">{{ c.label }}</span><X
          class="size-3.5 shrink-0 text-muted-foreground"
          aria-hidden="true"
        />
      </button>
    </div>
  </div>
</template>
