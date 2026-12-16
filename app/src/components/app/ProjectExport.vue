<script setup lang="ts">
/**
 * Export of a project, two formats: NDJSON (the whole project) and CSV (events or text, one
 * dataset at a time). Plain downloads, streamed by the server. Presentational.
 */
import { DownloadIcon } from "@lucide/vue";
import { computed, ref } from "vue";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import SettingsRow from "@/components/views/SettingsRow.vue";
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
  <div class="flex flex-col" data-testid="project-export">
    <div
      class="flex flex-col gap-0.5 border-b border-border px-3.5 py-2 text-sm text-muted-foreground"
    >
      <p>
        Downloads stream from the server. Large projects take a while: keep the
        tab open.
      </p>
      <p v-if="!canExport" data-testid="export-readonly">
        Only an owner or an admin can export.
      </p>
      <p
        v-else-if="exhausted"
        class="text-warning"
        data-testid="export-exhausted"
      >
        Daily export limit reached for this organization. Try again after 00:00
        UTC.
      </p>
    </div>

    <SettingsRow
      label="NDJSON · whole project"
      description="Evidence ledger and stored text of every environment, in one file. The complete copy."
      data-testid="export-ndjson"
    >
      <Button
        v-if="canExport && !exhausted"
        as-child
        variant="outline"
        size="sm"
        data-testid="export-ndjson-download"
      >
        <a :href="ndjsonHref" :download="`${filename}.ndjson`"
          ><DownloadIcon /> Download .ndjson</a
        >
      </Button>
      <Button
        v-else
        variant="outline"
        size="sm"
        disabled
        data-testid="export-ndjson-download"
      >
        <DownloadIcon /> Download .ndjson
      </Button>
    </SettingsRow>

    <SettingsRow
      label="CSV · pick a dataset"
      :description="`For spreadsheets. ${help}`"
      data-testid="export-csv"
    >
      <div class="flex items-center gap-2">
        <Label for="export-csv-dataset" class="sr-only">Dataset</Label>
        <Select v-model="dataset" :disabled="!canExport || exhausted">
          <SelectTrigger
            id="export-csv-dataset"
            size="sm"
            class="w-32"
            data-testid="export-csv-dataset"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem v-for="d in DATASETS" :key="d.value" :value="d.value">{{
              d.label
            }}</SelectItem>
          </SelectContent>
        </Select>
        <Button
          v-if="canExport && !exhausted"
          as-child
          variant="outline"
          size="sm"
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
          size="sm"
          disabled
          data-testid="export-csv-download"
        >
          <DownloadIcon /> Download .csv
        </Button>
      </div>
    </SettingsRow>
  </div>
</template>
