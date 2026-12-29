<script setup lang="ts">
/** What a score is and the three ways to get one, each with its link. Actions show only to who can do them. */
import { RouterLink } from "vue-router";
import CodeBlock from "@/components/views/CodeBlock.vue";
import { useOrgRole } from "@/composables/useOrgRole";
import { evalsSettingsPath } from "@/lib/evals";
import { environmentKeysPath, environmentPath } from "@/lib/nav";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  /** The range in words, e.g. "the last 30 days". */
  range: string;
}>();

const { can } = useOrgRole();

const example = `curl -X POST ${location.origin}/v1/scores \\
  -H "Authorization: Bearer $CTXFLOW_API_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{"scores":[{"traceId":"<trace id>","field":"rating","like":true}]}'`;

const LINK =
  "rounded-sm text-sm text-primary underline underline-offset-4 outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50";
</script>

<template>
  <div
    class="flex max-w-2xl flex-col gap-5 px-4 py-8 sm:px-6"
    data-testid="evals-empty"
  >
    <div>
      <h2 class="text-xl font-semibold">No scores in {{ range }}</h2>
      <p class="mt-1 text-muted-foreground">
        A score says how good an answer was. It belongs to a trace and fills one
        field: like or dislike, a value from 0 to 1, or a text.
      </p>
    </div>
    <ol class="flex flex-col divide-y divide-border border-y border-border">
      <li class="flex flex-col items-start gap-2 py-4">
        <h3 class="font-medium">Annotate a turn</h3>
        <p class="text-sm text-muted-foreground">
          {{
            can({ score: ["annotate"] })
              ? "Open a turn and fill the fields that you want."
              : "Owners, admins and members can annotate a turn."
          }}
        </p>
        <RouterLink
          :to="environmentPath(props.projectId, environmentId, 'conversations')"
          :class="LINK"
          data-testid="evals-empty-conversations"
          >Open Conversations</RouterLink
        >
      </li>
      <li class="flex flex-col items-start gap-2 py-4">
        <h3 class="font-medium">Send feedback from your application</h3>
        <p class="text-sm text-muted-foreground">
          Send the trace id and the value from your server, with an ingest key
          of this environment.
        </p>
        <CodeBlock
          class="w-full min-w-0"
          :code="example"
          testid="evals-empty-example"
          label="Copy the feedback example"
        />
        <RouterLink
          :to="environmentKeysPath(projectId, environmentId)"
          :class="LINK"
          data-testid="evals-empty-keys"
          >{{
            can({ apiKey: ["create"] })
              ? "Create an ingest key"
              : "See the ingest keys"
          }}</RouterLink
        >
      </li>
      <li class="flex flex-col items-start gap-2 py-4">
        <h3 class="font-medium">Configure fields</h3>
        <p class="text-sm text-muted-foreground">
          {{
            can({ score: ["configure"] })
              ? "Choose which fields people fill in this project."
              : "Owners and admins choose the fields of this project."
          }}
        </p>
        <RouterLink
          :to="evalsSettingsPath(projectId)"
          :class="LINK"
          data-testid="evals-empty-fields"
          >{{
            can({ score: ["configure"] })
              ? "Configure fields"
              : "Open Evals settings"
          }}</RouterLink
        >
      </li>
    </ol>
  </div>
</template>
