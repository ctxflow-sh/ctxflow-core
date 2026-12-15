<script setup lang="ts">
/**
 * What to do with a new key (SDK first): the secret once and the variables to set, from the SDK
 * or through a collector. The key dialog of the
 * project page and the first run show it; the secret lives only in the caller's ref.
 */
import { computed } from "vue";
import CodeBlock from "@/components/views/CodeBlock.vue";
import AgentPrompt from "@/components/app/AgentPrompt.vue";
import SecretOnce from "@/components/app/SecretOnce.vue";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  QUICKSTART_COLLECTOR_HREF,
  QUICKSTART_DIRECT_HREF,
  collectorSnippet,
  otlpEndpoint,
  otlpSnippet,
} from "@/lib/otlp";

const props = defineProps<{
  secret: string;
  /** Suffix of the test ids (the environment slug). */
  slug: string;
}>();

const origin = location.origin;
const endpoint = otlpEndpoint(origin);
const directSnippet = computed(() => otlpSnippet(endpoint, props.secret));
const collectorVars = computed(() => collectorSnippet(origin, props.secret));
</script>

<template>
  <div class="flex min-w-0 flex-col gap-4">
    <SecretOnce
      :secret="secret"
      :testid="`key-secret-${slug}`"
      :copy-testid="`key-copy-${slug}`"
    />
    <Tabs default-value="direct" class="min-w-0 gap-2">
      <TabsList class="w-full">
        <TabsTrigger value="direct" :data-testid="`key-tab-direct-${slug}`"
          >From the SDK</TabsTrigger
        >
        <TabsTrigger
          value="collector"
          :data-testid="`key-tab-collector-${slug}`"
          >Through your collector</TabsTrigger
        >
      </TabsList>
      <TabsContent value="collector" class="flex min-w-0 flex-col gap-2">
        <p class="text-sm text-muted-foreground">
          Optional. The collector adds the key, so the app only needs the
          collector address.
          <a
            :href="QUICKSTART_COLLECTOR_HREF"
            target="_blank"
            rel="noopener noreferrer"
            class="text-primary underline-offset-4 hover:underline"
            :data-testid="`key-docs-collector-${slug}`"
            >Collector guide</a
          >
        </p>
        <CodeBlock
          :code="collectorVars"
          :testid="`key-snippet-${slug}`"
          label="Copy the collector settings"
        />
      </TabsContent>
      <TabsContent value="direct" class="flex min-w-0 flex-col gap-2">
        <p class="text-sm text-muted-foreground">
          Point the ctxflow SDK at this environment. The key stays in the app.
          <a
            :href="QUICKSTART_DIRECT_HREF"
            target="_blank"
            rel="noopener noreferrer"
            class="text-primary underline-offset-4 hover:underline"
            :data-testid="`key-docs-direct-${slug}`"
            >SDK guide</a
          >
        </p>
        <CodeBlock
          :code="directSnippet"
          :testid="`key-snippet-direct-${slug}`"
          label="Copy the SDK settings"
        />
        <AgentPrompt />
      </TabsContent>
    </Tabs>
  </div>
</template>
