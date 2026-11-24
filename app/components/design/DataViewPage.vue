<script setup lang="ts">
/** Mockup-only page frame: back link, header, notes block, scenario index, then the scenarios. */
import { ChevronLeft } from "@lucide/vue";
import DesignNotes from "@/components/design/DesignNotes.vue";
import NavProposal from "@/components/design/NavProposal.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";

defineProps<{
  title: string;
  description?: string;
  /** Title of the notes block: "Proposed contract for shared/data-views.ts · ...". */
  notesTitle: string;
  scenarios: readonly { id: string; label: string }[];
}>();
</script>

<template>
  <div class="mx-auto max-w-6xl pb-16">
    <NuxtLink
      to="/design"
      class="mb-3 inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
      data-testid="back-to-design"
    >
      <ChevronLeft class="size-4" /> Design mockups
    </NuxtLink>
    <ViewHeader
      eyebrow="Observe · support-bot · M13"
      :title="title"
      :description="description"
    />
    <DesignNotes :title="notesTitle">
      <slot name="notes" />
      <h3>Proposed navigation</h3>
      <NavProposal />
    </DesignNotes>
    <nav class="mb-2 flex flex-wrap gap-1.5" data-testid="scenario-nav">
      <a
        v-for="n in scenarios"
        :key="n.id"
        :href="`#${n.id}`"
        class="rounded-md border border-border px-2.5 py-1 font-mono text-xs text-muted-foreground transition-colors hover:border-primary/50 hover:text-foreground"
        >{{ n.label }}</a
      >
    </nav>
    <slot />
  </div>
</template>
