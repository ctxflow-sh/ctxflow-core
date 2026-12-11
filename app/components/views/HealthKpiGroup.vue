<script setup lang="ts">
/**
 * One group of the data side of Health: a row of figure tiles in the style of the secondary row
 * (label, value, sub-line, sparkline, drill-down), then an optional list and a note. A tile without
 * a value shows "—" and its (i) says why.
 */
import { ChevronRight } from "@lucide/vue";
import { plainCodes } from "@/lib/signals";
import InfoPopover from "@/components/views/InfoPopover.vue";
import Sparkline from "@/components/views/Sparkline.vue";
import type { KpiGroup } from "@/lib/health-data";
import { TONE_TEXT } from "@/lib/state-tone";

defineProps<{ group: KpiGroup }>();
</script>

<template>
  <section
    class="flex flex-col gap-2"
    :data-testid="`health-group-${group.id}`"
  >
    <h2 class="text-sm font-medium">{{ group.title }}</h2>
    <div class="overflow-hidden rounded-lg border border-border bg-card">
      <ul
        :class="[
          '-mr-px -mb-px grid',
          group.kpis.length === 1
            ? 'grid-cols-1'
            : group.kpis.length === 3
              ? 'grid-cols-2 sm:grid-cols-3'
              : 'grid-cols-2 sm:grid-cols-4',
        ]"
        :data-testid="`health-group-${group.id}-kpis`"
      >
        <li
          v-for="k in group.kpis"
          :key="k.id"
          class="relative border-r border-b border-border"
        >
          <InfoPopover
            v-if="k.why"
            :label="k.label"
            :text="k.why.text"
            :unlocked-by="k.why.unlockedBy"
            :docs-path="k.why.docsPath"
            class="absolute top-2.5 right-3 z-10"
            :testid="`kpi-${k.id}-info`"
          />
          <NuxtLink
            :to="k.to"
            class="flex h-full items-center justify-between gap-2 px-4 py-3 transition-colors hover:bg-accent/30"
            :data-testid="`kpi-${k.id}`"
            :data-status="k.why ? 'unavailable' : 'available'"
          >
            <span class="flex min-w-0 flex-col">
              <span class="pr-6 text-xs text-muted-foreground">{{
                k.label
              }}</span>
              <span
                :class="[
                  'truncate text-lg font-semibold tabular-nums',
                  k.tone !== 'neutral' && TONE_TEXT[k.tone],
                ]"
                data-testid="kpi-value"
                >{{ k.value }}</span
              >
              <span
                v-if="k.sub"
                class="truncate text-xs text-muted-foreground tabular-nums"
                data-testid="kpi-sub"
                >{{ k.sub }}</span
              >
            </span>
            <Sparkline
              v-if="k.spark"
              :values="k.spark"
              class="shrink-0 text-muted-foreground"
            />
          </NuxtLink>
        </li>
      </ul>
    </div>

    <div
      v-if="group.linesTitle"
      class="rounded-lg border border-border bg-card"
      :data-testid="`health-group-${group.id}-lines`"
    >
      <p class="border-b border-border px-4 py-2 text-xs text-muted-foreground">
        {{ group.linesTitle }}
      </p>
      <p
        v-if="group.lines.length === 0 && group.emptyLines"
        class="px-4 py-2.5 text-sm text-muted-foreground"
        data-testid="kpi-lines-empty"
      >
        {{ group.emptyLines }}
      </p>
      <ul v-else class="divide-y divide-border">
        <li v-for="l in group.lines" :key="l.id">
          <component
            :is="l.to ? 'NuxtLink' : 'div'"
            :to="l.to ?? undefined"
            class="flex items-center gap-3 px-4 py-2.5 text-sm hover:bg-accent/30"
            :data-testid="`kpi-line-${l.id}`"
          >
            <span class="min-w-0 flex-1 truncate font-medium">{{
              l.subject
            }}</span>
            <span :class="TONE_TEXT[l.tone]">{{ l.what }}</span>
            <span
              v-if="l.when"
              class="hidden text-xs text-muted-foreground tabular-nums sm:inline"
              >{{ l.when }}</span
            >
            <ChevronRight
              v-if="l.to"
              class="size-4 shrink-0 text-muted-foreground"
              aria-hidden="true"
            />
          </component>
        </li>
      </ul>
      <NuxtLink
        v-if="group.more"
        :to="group.more.to"
        class="block border-t border-border px-4 py-2 text-sm text-primary underline-offset-2 hover:underline"
        data-testid="kpi-more"
        >{{ group.more.text }}</NuxtLink
      >
    </div>
    <p
      v-if="group.note"
      class="text-xs text-muted-foreground"
      data-testid="kpi-note"
    >
      {{ plainCodes(group.note) }}
    </p>
  </section>
</template>
