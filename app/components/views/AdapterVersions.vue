<script setup lang="ts">
/** Versions of one adapter, newest first, the open draft on top. */
import type { AdapterVersion } from "#shared/adapters";
import { Badge } from "@/components/ui/badge";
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
  versions: AdapterVersion[];
  /** Id of the latest published version (what the worker receives). */
  latestId: string | null;
}>();

/** `urn:ctxflow:semconv:0.1.0:adapter` as `adapter 0.1.0`; other ids as they are. */
function schemaLabel(id: string | null): string {
  if (id === null) return "-";
  const m = /^urn:ctxflow:semconv:([^:]+):adapter$/.exec(id);
  return m ? `adapter ${m[1]}` : id;
}
</script>

<template>
  <div>
    <div class="overflow-hidden rounded-lg border border-border">
      <Table data-testid="adapter-versions">
        <TableHeader>
          <TableRow>
            <TableHead>Version</TableHead>
            <TableHead>Status</TableHead>
            <TableHead>Published at</TableHead>
            <TableHead>Digest</TableHead>
            <TableHead>Key</TableHead>
            <TableHead>Schema</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow
            v-for="v in versions"
            :key="v.id"
            data-testid="version-row"
            :data-status="v.status"
          >
            <TableCell class="font-mono text-xs">{{
              v.configVersion ??
              `${String(v.document.name)}@${String(v.document.version)} (draft)`
            }}</TableCell>
            <TableCell>
              <Badge :variant="v.status === 'draft' ? 'soft' : 'outline'">{{
                v.status === "draft"
                  ? "draft"
                  : v.id === latestId
                    ? "latest"
                    : "published"
              }}</Badge>
            </TableCell>
            <TableCell class="text-[13px] text-muted-foreground tabular-nums">{{
              v.publishedAt ? `${formatDateTime(v.publishedAt)} UTC` : "-"
            }}</TableCell>
            <TableCell class="font-mono text-xs">{{ v.digest }}</TableCell>
            <TableCell class="font-mono text-xs text-muted-foreground">{{
              v.keyId ?? "-"
            }}</TableCell>
            <TableCell class="font-mono text-[11px] text-muted-foreground">{{
              schemaLabel(v.schemaId)
            }}</TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
    <p class="mt-2 max-w-3xl text-xs text-muted-foreground">
      Newest first, the open draft on top. There is no rollback: to go back,
      copy an old document into a new draft and publish it as a new version.
    </p>
  </div>
</template>
