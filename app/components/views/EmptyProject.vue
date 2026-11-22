<script setup lang="ts">
/** Empty project: no data has ever arrived. Tells how to connect (endpoint + API key) and links the docs. */
import { BookOpen, KeyRound } from "@lucide/vue";
import CodeBlock from "@/components/views/CodeBlock.vue";
import CopyId from "@/components/app/CopyId.vue";
import { Button } from "@/components/ui/button";

defineProps<{
  /** Project page where the API key is created. */
  keysHref: string;
}>();

const DOCS_HREF =
  "https://github.com/OscarRoLlo/ctxflow-core/blob/main/docs/onboarding.md";
const origin = useRequestURL().origin;
const endpoint = `${origin}/v1/traces`;
const snippet = `export OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=${endpoint}
export OTEL_EXPORTER_OTLP_TRACES_HEADERS="Authorization=Bearer <your API key>"
export OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf`;
</script>

<template>
  <section
    class="rounded-xl border border-border bg-card p-8"
    data-testid="empty-project"
  >
    <p
      class="font-mono text-[11px] tracking-[0.18em] text-brand-aqua uppercase"
    >
      No data yet
    </p>
    <h2 class="mt-2 text-xl font-semibold">
      Connect your agent to see it here
    </h2>
    <p class="mt-1 max-w-xl text-sm text-muted-foreground">
      ctxflow reads OpenTelemetry traces. Send them from your agent and the
      conversations, turns and tool calls appear within about a minute.
    </p>

    <ol class="mt-8 grid gap-6 lg:grid-cols-[1fr_1.4fr]">
      <li class="flex flex-col gap-3" data-testid="empty-step-key">
        <span class="font-mono text-xs text-muted-foreground"
          >01 · API key</span
        >
        <p class="text-sm">
          Create a key for this environment. The secret is shown once.
        </p>
        <div>
          <Button as-child size="sm" data-testid="empty-create-key">
            <NuxtLink :to="keysHref"><KeyRound /> Create an API key</NuxtLink>
          </Button>
        </div>
      </li>
      <li class="flex min-w-0 flex-col gap-3" data-testid="empty-step-send">
        <span class="font-mono text-xs text-muted-foreground"
          >02 · Send traces</span
        >
        <p class="flex flex-wrap items-center gap-1 text-sm">
          Endpoint
          <CopyId :value="endpoint" label="endpoint" testid="empty-endpoint" />
        </p>
        <CodeBlock :code="snippet" testid="empty-snippet" />
      </li>
    </ol>

    <div
      class="mt-8 flex items-center gap-2 border-t border-border pt-4 text-sm"
    >
      <BookOpen class="size-4 text-muted-foreground" aria-hidden="true" />
      <a
        :href="DOCS_HREF"
        target="_blank"
        rel="noopener"
        class="text-primary underline-offset-4 hover:underline"
        data-testid="empty-docs-link"
        >Getting started guide</a
      >
      <span class="text-muted-foreground"
        >: SDKs, headers, what is never sent.</span
      >
    </div>
  </section>
</template>
