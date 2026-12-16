<script setup lang="ts">
/** The compact workspace primitives of the UI kit, with fake ctxflow data. */
import { ref } from "vue";
import KpiStrip from "@/components/views/KpiStrip.vue";
import KpiTile from "@/components/views/KpiTile.vue";
import LinkTabs from "@/components/views/LinkTabs.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import SettingsRow from "@/components/views/SettingsRow.vue";
import SettingsSection from "@/components/views/SettingsSection.vue";
import SplitView from "@/components/views/SplitView.vue";
import Toolbar from "@/components/views/Toolbar.vue";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";

const TRACES = [
  { id: "9f3a1c", name: "chat.turn", spans: 14, ms: 2310, status: "ok" },
  { id: "4be7d0", name: "chat.turn", spans: 22, ms: 5840, status: "error" },
  { id: "c01a77", name: "rag.retrieve", spans: 6, ms: 420, status: "ok" },
  { id: "7d52e9", name: "chat.turn", spans: 18, ms: 3120, status: "ok" },
  { id: "e8a403", name: "tool.search_orders", spans: 4, ms: 880, status: "ok" },
] as const;
const GANTT = [
  { name: "chat.turn", start: 0, width: 100, depth: 0 },
  { name: "rag.retrieve", start: 4, width: 22, depth: 1 },
  { name: "llm.generate", start: 28, width: 58, depth: 1 },
  { name: "tool.search_orders", start: 50, width: 18, depth: 2 },
] as const;

const picked = ref<string | null>("4be7d0");
const sheetOpen = ref(false);
const agent = ref("all");
const tab = ref("spans");
const retention = ref("30");
const redact = ref(true);
</script>

<template>
  <div class="flex flex-col gap-8">
    <div class="border border-border" data-testid="kit-kpis">
      <PanelHeader title="KpiStrip" count="4" />
      <KpiStrip :cols="4">
        <KpiTile
          title="Answer quality"
          value="94%"
          tone="ok"
          sub="48 of 51 turns"
          :to="{ path: '/ui-kit' }"
          :ratio="0.94"
          info="Share of turns that finished without an issue."
          testid="kit-tile-quality"
        />
        <KpiTile
          title="Index freshness"
          value="6 h"
          tone="attention"
          sub="2 sources behind"
          :ratio="0.4"
          testid="kit-tile-fresh"
        />
        <KpiTile
          title="Failed tool calls"
          value="12"
          tone="failed"
          sub="last 24 h"
          testid="kit-tile-tools"
        />
        <KpiTile
          title="Citations"
          :unavailable="{ reason: 'The agent sends no citation marks yet.' }"
          testid="kit-tile-cite"
        />
      </KpiStrip>
    </div>

    <div class="border border-border" data-testid="kit-toolbar">
      <PanelHeader title="Toolbar" />
      <Toolbar v-model:open="sheetOpen" :active-count="1">
        <template #leading>
          <Tabs v-model="tab">
            <TabsList variant="underline" aria-label="Kit tabs">
              <TabsTrigger value="spans">Spans</TabsTrigger>
              <TabsTrigger value="tree">Tree</TabsTrigger>
            </TabsList>
          </Tabs>
        </template>
        <template #filters="{ inSheet }">
          <Input
            size="sm"
            class="w-44 text-[13px]"
            :class="inSheet && 'w-full'"
            placeholder="Search traces"
            aria-label="Search traces"
          />
          <select
            v-model="agent"
            class="h-8 rounded-md border border-input bg-background px-2 text-[13px]"
            aria-label="Agent"
          >
            <option value="all">All agents</option>
            <option value="trix">Trix</option>
          </select>
        </template>
        <template #trailing>
          <Button variant="outline" size="sm">Refresh</Button>
        </template>
      </Toolbar>
    </div>

    <div class="border border-border" data-testid="kit-linktabs">
      <PanelHeader title="LinkTabs · underline" />
      <div class="px-3 py-1">
        <LinkTabs
          variant="underline"
          label="Kit sections"
          testid="kit-linktabs-nav"
          item-testid="kit-linktab-"
          current="docs"
          :tabs="[
            { id: 'docs', label: 'Documents', to: '/ui-kit' },
            { id: 'chunks', label: 'Chunks', to: '/ui-kit' },
          ]"
        />
      </div>
    </div>

    <div
      class="flex h-[460px] flex-col border border-border"
      data-testid="kit-split"
    >
      <PanelHeader title="SplitView · vertical" count="5">
        <Button variant="ghost" size="sm" @click="picked = null">Close</Button>
      </PanelHeader>
      <SplitView
        :open="picked !== null"
        orientation="vertical"
        storage-key="kit.split"
        label="Traces"
        @close="picked = null"
      >
        <template #detail-header>
          <span class="truncate font-mono">trace {{ picked }}</span>
          <Badge variant="outline">5.8 s</Badge>
        </template>
        <template #detail>
          <ul class="flex flex-col gap-1 p-3 font-mono text-xs">
            <li
              v-for="g in GANTT"
              :key="g.name"
              class="relative h-5"
              :style="{ paddingLeft: `${g.depth * 12}px` }"
            >
              <span
                class="absolute inset-y-0.5 flex items-center overflow-hidden rounded-sm bg-primary/25 px-1.5 whitespace-nowrap"
                :style="{ left: `${g.start}%`, width: `${g.width}%` }"
                >{{ g.name }}</span
              >
            </li>
          </ul>
        </template>
        <template #list>
          <Table size="dense">
            <TableHeader>
              <TableRow>
                <TableHead>Trace</TableHead>
                <TableHead>Name</TableHead>
                <TableHead class="text-right">Spans</TableHead>
                <TableHead class="text-right">Duration</TableHead>
                <TableHead>Status</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow
                v-for="t in TRACES"
                :key="t.id"
                class="cursor-pointer"
                :data-state="picked === t.id ? 'selected' : undefined"
                @click="picked = t.id"
              >
                <TableCell class="font-mono">{{ t.id }}</TableCell>
                <TableCell>{{ t.name }}</TableCell>
                <TableCell class="text-right tabular-nums">{{
                  t.spans
                }}</TableCell>
                <TableCell class="text-right tabular-nums"
                  >{{ t.ms }} ms</TableCell
                >
                <TableCell
                  :class="t.status === 'error' ? 'text-destructive' : ''"
                  >{{ t.status }}</TableCell
                >
              </TableRow>
            </TableBody>
          </Table>
        </template>
      </SplitView>
    </div>

    <div
      class="flex h-72 flex-col border border-border"
      data-testid="kit-split-h"
    >
      <PanelHeader title="SplitView · horizontal" />
      <SplitView
        :open="picked !== null"
        storage-key="kit.split-h"
        label="Documents"
        @close="picked = null"
      >
        <template #detail-header
          ><span class="truncate">refund-policy.md</span></template
        >
        <template #detail
          ><p class="p-3 text-sm text-muted-foreground">
            14 chunks, last read 3 h ago.
          </p></template
        >
        <template #list>
          <p class="p-3 text-sm text-muted-foreground">
            Pick a trace in the table above to open both splits.
          </p>
        </template>
      </SplitView>
    </div>

    <div class="border border-border" data-testid="kit-settings">
      <SettingsSection title="Privacy">
        <SettingsRow
          label="Retention"
          description="How long raw payloads are kept before they are dropped."
          for="kit-retention"
        >
          <Input id="kit-retention" v-model="retention" size="sm" />
        </SettingsRow>
        <SettingsRow
          label="Redact prompts"
          description="Store hashes of the prompt text instead of the text."
        >
          <Switch v-model="redact" aria-label="Redact prompts" />
        </SettingsRow>
      </SettingsSection>
    </div>

    <Panel :border="['b']" class="border border-border">
      <template #header><PanelHeader title="Panel" count="2" /></template>
      <p class="p-3 text-sm text-muted-foreground">
        Edge-to-edge section: no radius, no shadow.
      </p>
    </Panel>
  </div>
</template>
