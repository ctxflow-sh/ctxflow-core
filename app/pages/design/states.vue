<script setup lang="ts">
/** Mockup: every partial state of the views, side by side. */
import EmptyProject from "@/components/views/EmptyProject.vue";
import RatioStat from "@/components/views/RatioStat.vue";
import UnavailableBanner from "@/components/views/UnavailableBanner.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import WaitingForData from "@/components/views/WaitingForData.vue";
import KitSection from "@/components/app/KitSection.vue";
import { capabilitiesFor, metricsFor, missingSignals } from "@/design/fixtures";

useHead({ title: "Partial states · design · ctxflow" });
const caps = capabilitiesFor("unavailable");
const metrics = metricsFor("unavailable").metrics.filter((m) =>
  ["M3", "M4", "M8"].includes(m.id),
);

const BANNERS = [
  { what: "Actions per user", needs: ["S2", "S3"] },
  { what: "The consulted catalog", needs: ["S4"] },
  { what: "Used and assessed counts", needs: ["S7"] },
  { what: "Tool calls", needs: ["S3"] },
] as const;
</script>

<template>
  <div class="mx-auto max-w-4xl pb-16">
    <ViewHeader
      eyebrow="M08 · design"
      title="Partial states"
      description="What each view shows when the environment lacks a signal, and what it shows before any data arrives. The reasons and integrations come from the real capabilities and metric catalogs."
    />

    <KitSection title="Not available, per view">
      <div class="flex flex-col gap-4" data-testid="states-banners">
        <UnavailableBanner
          v-for="b in BANNERS"
          :key="b.what"
          :what="b.what"
          :missing="missingSignals(caps, [...b.needs])"
        />
      </div>
    </KitSection>

    <KitSection title="Not available, per metric (never 0 %)">
      <div class="grid gap-4 md:grid-cols-3" data-testid="states-metrics">
        <RatioStat v-for="m in metrics" :key="m.id" :metric="m" />
      </div>
    </KitSection>

    <KitSection title="Empty project">
      <EmptyProject keys-href="/projects" />
    </KitSection>

    <KitSection title="Waiting for first data">
      <WaitingForData :caps="capabilitiesFor('waiting')" />
    </KitSection>
  </div>
</template>
