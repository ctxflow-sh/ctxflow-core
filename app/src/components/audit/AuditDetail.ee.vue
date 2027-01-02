<!-- SPDX-License-Identifier: LicenseRef-ctxflow-SUL -->
<script setup lang="ts">
/** One change of the audit log: what, when, who, where and each field before and after. */
import { computed } from "vue";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import type { AuditEvent } from "@/generated/api/types.gen";
import {
  fieldLabel,
  itemOf,
  placeOf,
  sentenceOf,
  valueText,
} from "@/lib/audit.ee";

const props = defineProps<{
  event: AuditEvent;
  who: { name: string; note: string };
}>();

/** `2027-01-02 14:32:07 UTC`. */
const when = computed(
  () =>
    `${new Date(props.event.occurredAt).toISOString().slice(0, 19).replace("T", " ")} UTC`,
);
const fields = computed(() => Object.entries(props.event.changes));
</script>

<template>
  <div class="flex flex-col gap-3 px-3.5 py-3 text-[13px]">
    <div class="flex flex-col gap-0.5">
      <h2 class="text-sm font-semibold break-words">{{ sentenceOf(event) }}</h2>
      <code class="font-mono text-xs text-muted-foreground">{{
        event.action
      }}</code>
    </div>
    <dl class="grid grid-cols-[4.5rem_minmax(0,1fr)] gap-x-2.5 gap-y-1.5">
      <dt class="text-muted-foreground">When</dt>
      <dd class="font-mono text-xs">{{ when }}</dd>
      <dt class="text-muted-foreground">Who</dt>
      <dd class="break-words">
        {{ who.name }}
        <span class="text-muted-foreground">{{ who.note }}</span>
      </dd>
      <dt class="text-muted-foreground">Item</dt>
      <dd class="break-words">{{ itemOf(event) }}</dd>
      <dt class="text-muted-foreground">Where</dt>
      <dd>{{ placeOf(event) }}</dd>
    </dl>
    <Table
      v-if="fields.length > 0"
      size="dense"
      class="table-fixed"
      aria-label="Changed fields"
    >
      <TableHeader>
        <TableRow>
          <TableHead class="w-1/3">Field</TableHead>
          <TableHead>Before</TableHead>
          <TableHead>After</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        <TableRow
          v-for="[field, change] in fields"
          :key="field"
          :data-testid="`audit-field-${field}`"
        >
          <TableCell class="whitespace-normal text-muted-foreground">{{
            fieldLabel(field)
          }}</TableCell>
          <TableCell
            class="break-all whitespace-normal text-muted-foreground"
            :data-testid="`audit-field-${field}-before`"
            >{{ valueText(change.from) }}</TableCell
          >
          <TableCell
            class="break-all whitespace-normal"
            :data-testid="`audit-field-${field}-after`"
            >{{ valueText(change.to) }}</TableCell
          >
        </TableRow>
      </TableBody>
    </Table>
    <p class="text-xs text-muted-foreground">
      Secret values are never stored: a changed secret shows as changed.
    </p>
  </div>
</template>
