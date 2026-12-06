<script setup lang="ts">
/**
 * Export of a project, two formats: NDJSON (the whole project) and CSV (events or text, one
 * dataset at a time). Plain downloads, streamed by the server. Presentational.
 */
import { DownloadIcon } from "@lucide/vue";
import { computed, ref } from "vue";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";

const props = defineProps<{
  /** Download URL of the whole project as NDJSON. */
  ndjsonHref: string;
  /** Download URL of the CSV per dataset. */
  csvHref: Record<CsvDataset, string>;
  /** File name without extension. */
  filename: string;
  /** Owner or admin only. */
  canExport?: boolean;
  /** The organization used up its daily exports: both downloads are disabled. */
  exhausted?: boolean;
}>();

type CsvDataset = "events" | "text";
const DATASETS: { value: CsvDataset; label: string; help: string }[] = [
  { value: "events", label: "Events", help: "One row per ledger event." },
  { value: "text", label: "Text", help: "One row per stored span text." },
];
const dataset = ref<CsvDataset>("events");
const help = computed(
  () => DATASETS.find((d) => d.value === dataset.value)?.help ?? "",
);
</script>

<template>
  <div class="flex flex-col gap-4" data-testid="project-export">
    <div class="flex flex-col gap-0.5">
      <h3 class="text-sm font-medium">Export project data</h3>
      <p class="text-sm text-muted-foreground">
        Downloads stream from the server. Large projects take a while: keep the
        tab open.
      </p>
      <p
        v-if="!canExport"
        class="text-sm text-muted-foreground"
        data-testid="export-readonly"
      >
        Only an owner or an admin can export.
      </p>
      <p
        v-else-if="exhausted"
        class="text-sm text-warning"
        data-testid="export-exhausted"
      >
        Daily export limit reached for this organization. Try again after 00:00
        UTC.
      </p>
    </div>

    <div
      class="flex flex-col divide-y divide-border rounded-xl border border-border bg-card"
    >
      <div
        class="flex flex-col gap-3 p-4 sm:flex-row sm:items-center sm:justify-between"
        data-testid="export-ndjson"
      >
        <div class="flex flex-col gap-0.5">
          <span class="text-sm font-medium">NDJSON · whole project</span>
          <span class="text-sm text-muted-foreground"
            >Evidence ledger and stored text of every environment, in one file.
            The complete copy.</span
          >
        </div>
        <Button
          v-if="canExport && !exhausted"
          as-child
          variant="outline"
          class="shrink-0"
          data-testid="export-ndjson-download"
        >
          <a :href="ndjsonHref" :download="`${filename}.ndjson`"
            ><DownloadIcon /> Download .ndjson</a
          >
        </Button>
        <Button
          v-else
          variant="outline"
          class="shrink-0"
          disabled
          data-testid="export-ndjson-download"
        >
          <DownloadIcon /> Download .ndjson
        </Button>
      </div>

      <div
        class="flex flex-col gap-3 p-4 sm:flex-row sm:items-end sm:justify-between"
        data-testid="export-csv"
      >
        <div class="flex flex-col gap-0.5">
          <span class="text-sm font-medium">CSV · pick a dataset</span>
          <span class="text-sm text-muted-foreground"
            >For spreadsheets. {{ help }}</span
          >
        </div>
        <div class="flex items-end gap-3">
          <div class="flex flex-col gap-1.75">
            <Label for="export-csv-dataset" class="text-xs">Dataset</Label>
            <Select v-model="dataset" :disabled="!canExport || exhausted">
              <SelectTrigger
                id="export-csv-dataset"
                class="w-32"
                data-testid="export-csv-dataset"
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem
                  v-for="d in DATASETS"
                  :key="d.value"
                  :value="d.value"
                  >{{ d.label }}</SelectItem
                >
              </SelectContent>
            </Select>
          </div>
          <Button
            v-if="canExport && !exhausted"
            as-child
            variant="outline"
            class="shrink-0"
            data-testid="export-csv-download"
          >
            <a
              :href="props.csvHref[dataset]"
              :download="`${filename}-${dataset}.csv`"
              ><DownloadIcon /> Download .csv</a
            >
          </Button>
          <Button
            v-else
            variant="outline"
            class="shrink-0"
            disabled
            data-testid="export-csv-download"
          >
            <DownloadIcon /> Download .csv
          </Button>
        </div>
      </div>
    </div>
  </div>
</template>
