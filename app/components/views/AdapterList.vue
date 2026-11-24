<script setup lang="ts">
/** Adapters of an environment: latest published version and open draft of each. */
import { FilePenLine } from "@lucide/vue";
import type { AdapterSummary } from "#shared/adapters";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatDateTime } from "@/lib/format";

defineProps<{
  adapters: AdapterSummary[];
  /** Owner or admin: the row offers to edit. Others only see the versions. */
  canManage: boolean;
  selectedId: string | null;
  /** A request is pending: the actions that switch adapter wait for it. */
  busy?: boolean;
}>();
defineEmits<{ edit: [id: string]; versions: [id: string] }>();
</script>

<template>
  <div>
    <div class="overflow-hidden rounded-lg border border-border">
      <Table data-testid="adapter-list">
        <TableHeader>
          <TableRow>
            <TableHead>Name</TableHead>
            <TableHead>Kind</TableHead>
            <TableHead>Latest published</TableHead>
            <TableHead>Published at</TableHead>
            <TableHead>Draft</TableHead>
            <TableHead class="text-right">
              <span class="sr-only">Actions</span>
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow
            v-for="a in adapters"
            :key="a.id"
            data-testid="adapter-row"
            :data-adapter="a.name"
            :data-state="a.id === selectedId ? 'selected' : undefined"
          >
            <TableCell class="font-mono text-[13px]">{{ a.name }}</TableCell>
            <TableCell>
              <Badge variant="outline" data-testid="adapter-kind">{{
                a.kind
              }}</Badge>
            </TableCell>
            <TableCell class="font-mono text-xs">
              <span
                v-if="a.published"
                class="text-foreground"
                data-testid="adapter-config-version"
                >{{ a.published.configVersion }}</span
              >
              <span
                v-else
                class="text-muted-foreground"
                data-testid="adapter-unpublished"
                >never published (the worker does not receive it)</span
              >
            </TableCell>
            <TableCell class="text-[13px] text-muted-foreground tabular-nums">
              {{
                a.published?.publishedAt
                  ? `${formatDateTime(a.published.publishedAt)} UTC`
                  : "-"
              }}
            </TableCell>
            <TableCell>
              <Badge
                v-if="a.draft"
                variant="soft"
                data-testid="adapter-has-draft"
                ><FilePenLine /> draft
                <span class="font-mono">{{
                  a.draft.digest?.slice(0, 8)
                }}</span></Badge
              >
              <span v-else class="text-xs text-muted-foreground">none</span>
            </TableCell>
            <TableCell class="text-right">
              <Button
                variant="ghost"
                size="sm"
                type="button"
                data-testid="show-versions"
                :disabled="busy"
                @click="$emit('versions', a.id)"
                >Versions</Button
              >
              <Button
                v-if="canManage"
                variant="ghost"
                size="sm"
                type="button"
                data-testid="edit-draft"
                :disabled="busy"
                @click="$emit('edit', a.id)"
                >{{ a.draft ? "Edit draft" : "New draft" }}</Button
              >
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
    <p class="mt-2 max-w-3xl text-xs text-muted-foreground">
      The worker applies the latest published version of each adapter, never the
      draft. A row with no published version is shown as such, so nobody
      believes the worker already observes it.
    </p>
  </div>
</template>
