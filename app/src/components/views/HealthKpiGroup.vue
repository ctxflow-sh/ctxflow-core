<script setup lang="ts">
/**
 * One group of the data side of Health as a panel: a row per figure (label, value, sub-line,
 * sparkline, drill-down), then an optional list under its own title and a note. A figure without a
 * value shows "—" and its (i) says why.
 */
import { RouterLink } from "vue-router";
import { ChevronRight } from "@lucide/vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import Sparkline from "@/components/views/Sparkline.vue";
import type { KpiGroup } from "@/lib/health-data";
import { TONE_TEXT } from "@/lib/state-tone";

defineProps<{ group: KpiGroup }>();
</script>

<template>
  <Panel :data-testid="`health-group-${group.id}`">
    <template #header><PanelHeader :title="group.title" /></template>
    <ul :data-testid="`health-group-${group.id}-kpis`">
      <li
        v-for="k in group.kpis"
        :key="k.id"
        class="relative border-b border-border/60"
      >
        <RouterLink
          :to="k.to"
          class="flex items-center gap-x-2.5 px-3.5 py-1.5 text-[13px] transition-colors hover:bg-accent/30"
          :class="k.subBelow && 'flex-wrap'"
          :data-testid="k.testids?.row ?? `kpi-${k.id}`"
          :data-status="k.why ? 'unavailable' : 'available'"
        >
          <span
            class="flex-1 whitespace-nowrap text-muted-foreground"
            :data-testid="k.testids?.label"
            >{{ k.label }}</span
          >
          <!-- Next to a sub-line the value stays whole; alone (a date) it may take two lines. -->
          <span
            :class="[
              'font-mono font-medium tabular-nums',
              k.sub && 'shrink-0 whitespace-nowrap',
              k.tone !== 'neutral' && TONE_TEXT[k.tone],
            ]"
            :data-testid="k.testids?.value ?? 'kpi-value'"
            >{{ k.value }}</span
          >
          <span
            v-if="k.sub"
            class="min-w-0 truncate text-xs text-muted-foreground tabular-nums"
            :class="k.subBelow && 'order-last w-full'"
            :title="k.sub"
            data-testid="kpi-sub"
            >{{ k.sub }}</span
          >
          <!-- The line of a sub-line that is not there: the row keeps its height. -->
          <span
            v-else-if="k.subBelow"
            class="order-last w-full text-xs"
            aria-hidden="true"
            >&#8203;</span
          >
          <Sparkline
            v-if="k.spark"
            :values="k.spark"
            class="hidden shrink-0 text-muted-foreground max-md:block xl:block"
          />
          <!-- Room for the (i) that sits over this end of the row. -->
          <span
            v-if="k.why ?? k.hint"
            class="w-5 shrink-0"
            aria-hidden="true"
          />
        </RouterLink>
        <InfoPopover
          v-if="k.why ?? k.hint"
          :label="k.label"
          :text="k.why?.text ?? k.hint"
          :unlocked-by="k.why?.unlockedBy"
          :docs-path="k.why?.docsPath"
          class="absolute top-1/2 right-3 z-10 -translate-y-1/2"
          :testid="`kpi-${k.id}-info`"
        />
      </li>
    </ul>

    <div
      v-if="group.linesTitle && (group.lines.length > 0 || group.emptyLines)"
      :data-testid="`health-group-${group.id}-lines`"
    >
      <PanelHeader :title="group.linesTitle" class="border-t" />
      <p
        v-if="group.lines.length === 0 && group.emptyLines"
        class="px-3.5 py-2 text-[13px] text-muted-foreground"
        data-testid="kpi-lines-empty"
      >
        {{ group.emptyLines }}
      </p>
      <ul v-else>
        <li
          v-for="l in group.lines"
          :key="l.id"
          class="border-b border-border/60"
        >
          <component
            :is="l.to ? RouterLink : 'div'"
            :to="l.to ?? undefined"
            :class="[
              'flex items-center gap-2.5 px-3.5 py-1.5 text-[13px]',
              l.to && 'transition-colors hover:bg-accent/30',
            ]"
            :data-testid="`kpi-line-${l.id}`"
          >
            <span class="min-w-0 flex-1 truncate font-mono text-xs">{{
              l.subject
            }}</span>
            <span :class="['text-xs', TONE_TEXT[l.tone]]">{{ l.what }}</span>
            <span
              v-if="l.when"
              class="hidden text-xs text-muted-foreground tabular-nums sm:inline"
              >{{ l.when }}</span
            >
            <ChevronRight
              v-if="l.to"
              class="size-3.5 shrink-0 text-muted-foreground"
              aria-hidden="true"
            />
          </component>
        </li>
      </ul>
      <RouterLink
        v-if="group.more"
        :to="group.more.to"
        class="block px-3.5 py-1.5 text-xs text-primary underline-offset-2 hover:underline"
        data-testid="kpi-more"
        >{{ group.more.text }}</RouterLink
      >
    </div>
    <p
      v-if="group.note"
      class="px-3.5 py-1.5 text-[11px] text-muted-foreground"
      data-testid="kpi-note"
    >
      {{ group.note }}
    </p>
  </Panel>
</template>
