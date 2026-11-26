<script setup lang="ts">
/**
 * What to do with a new key (ADR-014, SDK first): the secret once, the custody toggle (off by
 * default) and the variables to set, from the SDK or through a collector. The key dialog of the
 * project page and the first run show it; the secret lives only in the caller's ref.
 */
import CodeBlock from "@/components/views/CodeBlock.vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import SecretOnce from "@/components/app/SecretOnce.vue";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { CUSTODY_GUIDE_PATH } from "#shared/docs";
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

const origin = useRequestURL().origin;
const endpoint = otlpEndpoint(origin);
/** Custody chosen here (ADR-014): off by default, so the snippets need no HMAC key. */
const custody = ref(false);
const directSnippet = computed(() =>
  otlpSnippet(endpoint, props.secret, custody.value),
);
const collectorVars = computed(() =>
  collectorSnippet(origin, props.secret, custody.value),
);
</script>

<template>
  <div class="flex min-w-0 flex-col gap-4">
    <SecretOnce
      :secret="secret"
      :testid="`key-secret-${slug}`"
      :copy-testid="`key-copy-${slug}`"
    />
    <div
      class="flex items-center gap-3 rounded-md border border-border px-3 py-2"
    >
      <Switch
        :id="`key-custody-${slug}`"
        v-model="custody"
        :data-testid="`key-custody-${slug}`"
      />
      <div class="flex min-w-0 flex-col">
        <Label :for="`key-custody-${slug}`" class="flex items-center gap-1"
          >Custody
          <InfoPopover
            label="custody"
            :docs-path="CUSTODY_GUIDE_PATH"
            :testid="`key-custody-info-${slug}`"
          >
            <p>
              Off (the default): the SDK sends the text of prompts, answers,
              chunks and tool results, and needs no key.
            </p>
            <p>
              On: the text is removed before it leaves your network, in the SDK
              or in your collector. Ids and hashes are keyed with your
              CTXFLOW_HMAC_KEY: set the same key in the agent and the ingestion,
              or they do not join.
            </p>
          </InfoPopover></Label
        >
        <span
          class="text-xs text-muted-foreground"
          :data-testid="`key-custody-line-${slug}`"
          >{{
            custody
              ? "Text stays in your network; ids and hashes use a key you generate."
              : "Off: text is sent to ctxflow; no key needed."
          }}</span
        >
      </div>
    </div>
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
          <NuxtLink
            :to="QUICKSTART_COLLECTOR_HREF"
            target="_blank"
            class="text-primary underline-offset-4 hover:underline"
            :data-testid="`key-docs-collector-${slug}`"
            >Collector guide</NuxtLink
          >
        </p>
        <CodeBlock :code="collectorVars" :testid="`key-snippet-${slug}`" />
      </TabsContent>
      <TabsContent value="direct" class="flex min-w-0 flex-col gap-2">
        <p class="text-sm text-muted-foreground">
          Point the ctxflow SDK at this environment. The key stays in the app.
          <NuxtLink
            :to="QUICKSTART_DIRECT_HREF"
            target="_blank"
            class="text-primary underline-offset-4 hover:underline"
            :data-testid="`key-docs-direct-${slug}`"
            >SDK guide</NuxtLink
          >
        </p>
        <CodeBlock
          :code="directSnippet"
          :testid="`key-snippet-direct-${slug}`"
        />
      </TabsContent>
    </Tabs>
  </div>
</template>
