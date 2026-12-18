<script setup lang="ts">
/**
 * Waiting for the first data: one line, the four first signals as dots, and the how-to behind an
 * (i). No signal codes on screen.
 */
import { computed } from "vue";
import { BookOpen, Copy, RefreshCw } from "@lucide/vue";
import AgentPrompt from "@/components/app/AgentPrompt.vue";
import CopyId from "@/components/app/CopyId.vue";
import { Button } from "@/components/ui/button";
import InfoPopover from "@/components/views/InfoPopover.vue";
import { agentPrompt } from "@/lib/agent-prompt";
import { copyText } from "@/lib/clipboard";
import { DOCS_HREF, otlpEndpoint } from "@/lib/otlp";
import type { AnalyticsEnvironmentCapabilitiesBody as EnvironmentCapabilities } from "@/generated/api/types.gen";

const props = defineProps<{ caps: EnvironmentCapabilities }>();
defineEmits<{ check: [] }>();

const endpoint = otlpEndpoint(location.origin);

/** The signals a first trace usually carries, in the order they show up. */
const AWAITED = ["agent-turns", "identity", "tools", "retrieval-ids"] as const;
const rows = computed(() =>
  props.caps.signals.filter((s) => AWAITED.some((a) => a === s.signal)),
);
</script>

<template>
  <section class="p-2 sm:p-4" data-testid="waiting-for-data">
    <p class="flex items-center gap-2.5 text-base font-medium">
      <span class="relative flex size-2.5" aria-hidden="true">
        <span
          class="absolute inline-flex size-full animate-ping rounded-full bg-muted-foreground/60 motion-reduce:animate-none"
        />
        <span class="relative size-2.5 rounded-full bg-muted-foreground" />
      </span>
      Waiting for the first trace
      <InfoPopover label="waiting for data" testid="waiting-info">
        <p class="flex flex-wrap items-center gap-1">
          Send to
          <CopyId
            :value="endpoint"
            label="endpoint"
            testid="waiting-endpoint"
          />
          with the key as a Bearer token.
        </p>
        <p data-testid="waiting-hint">
          Data shows up to a minute after a turn ends; this page refreshes by
          itself.
        </p>
        <AgentPrompt />
        <p class="text-muted-foreground">
          Still empty? Look for 401 in the collector log: a key ctxflow does not
          know leaves no trace here.
        </p>
        <div class="flex items-center gap-3">
          <Button
            variant="outline"
            size="sm"
            data-testid="waiting-check"
            @click="$emit('check')"
          >
            <RefreshCw /> Check again
          </Button>
          <a
            :href="DOCS_HREF"
            target="_blank"
            rel="noopener noreferrer"
            class="inline-flex items-center gap-1 text-primary underline underline-offset-2"
            data-testid="waiting-docs-link"
            ><BookOpen class="size-3.5" aria-hidden="true" />guide</a
          >
        </div>
      </InfoPopover>
    </p>
    <Button
      variant="outline"
      size="sm"
      class="mt-3"
      type="button"
      data-testid="waiting-copy-prompt"
      @click="copyText(agentPrompt())"
    >
      <Copy /> Copy prompt for your coding agent
    </Button>
    <ul
      class="mt-3 flex flex-wrap gap-x-5 gap-y-1.5 text-sm"
      data-testid="waiting-signals"
    >
      <li
        v-for="s in rows"
        :key="s.signal"
        class="inline-flex items-center gap-1.5"
        :data-testid="`waiting-${s.signal}`"
        :data-present="s.present"
      >
        <span
          :class="[
            'size-2 rounded-full',
            s.present ? 'bg-success' : 'border-2 border-muted-foreground/60',
          ]"
          aria-hidden="true"
        />
        <span :class="s.present ? '' : 'text-muted-foreground'">{{
          s.name
        }}</span>
        <span class="sr-only">{{ s.present ? "received" : "waiting" }}</span>
      </li>
    </ul>
  </section>
</template>
