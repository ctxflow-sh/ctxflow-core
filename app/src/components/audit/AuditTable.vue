<script setup lang="ts">
/** The changes of a page, newest first, under a band per day. */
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
import { placeOf, sentenceOf, summaryOf } from "@/lib/audit";
import { formatDate, hourMinuteOf } from "#shared/format-time";

const props = defineProps<{
  events: AuditEvent[];
  /** Id of the event shown in the detail. */
  open: string | null;
  /** Who did each event, as the row writes it: a name and the role or kind after it. */
  who: (event: AuditEvent) => { name: string; note: string };
}>();
const emit = defineEmits<{ open: [id: string] }>();

/** `Today`, `Yesterday`, else the date, in the viewer's zone. */
function bandOf(day: string): string {
  const now = new Date();
  if (day === formatDate(now.toISOString())) return "Today";
  now.setDate(now.getDate() - 1);
  return day === formatDate(now.toISOString()) ? "Yesterday" : day;
}

const days = computed(() => {
  const out: { day: string; label: string; events: AuditEvent[] }[] = [];
  for (const event of props.events) {
    const day = formatDate(event.occurredAt);
    const last = out.at(-1);
    if (last?.day === day) last.events.push(event);
    else out.push({ day, label: bandOf(day), events: [event] });
  }
  return out;
});
</script>

<template>
  <Table size="dense" class="table-fixed" aria-label="Changes">
    <TableHeader>
      <TableRow>
        <TableHead class="w-16">Time</TableHead>
        <TableHead class="w-1/4">Who</TableHead>
        <TableHead>Change</TableHead>
        <TableHead class="w-1/5 max-md:hidden">Where</TableHead>
      </TableRow>
    </TableHeader>
    <TableBody>
      <template v-for="group in days" :key="group.day">
        <TableRow class="bg-sidebar hover:bg-sidebar">
          <TableCell
            colspan="4"
            class="h-7 py-0 text-xs text-muted-foreground"
            >{{ group.label }}</TableCell
          >
        </TableRow>
        <TableRow
          v-for="event in group.events"
          :key="event.id"
          class="h-[38px] cursor-pointer outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:ring-inset aria-[current=true]:bg-accent"
          tabindex="0"
          :aria-current="open === event.id ? 'true' : undefined"
          :data-testid="`audit-row-${event.id}`"
          @click="emit('open', event.id)"
          @keydown.enter="emit('open', event.id)"
          @keydown.space.prevent="emit('open', event.id)"
        >
          <TableCell class="font-mono text-xs text-muted-foreground">{{
            hourMinuteOf(new Date(event.occurredAt))
          }}</TableCell>
          <TableCell class="truncate"
            >{{ who(event).name }}
            <span class="text-xs text-muted-foreground">{{
              who(event).note
            }}</span></TableCell
          >
          <TableCell class="truncate" :title="sentenceOf(event)"
            >{{ sentenceOf(event) }}
            <span class="text-muted-foreground"
              >{{ summaryOf(event).label }}
              <template v-if="summaryOf(event).from !== undefined"
                ><s>{{ summaryOf(event).from }}</s>
                {{ summaryOf(event).to }}</template
              ></span
            ></TableCell
          >
          <TableCell class="truncate text-muted-foreground max-md:hidden">{{
            placeOf(event)
          }}</TableCell>
        </TableRow>
      </template>
    </TableBody>
  </Table>
</template>
