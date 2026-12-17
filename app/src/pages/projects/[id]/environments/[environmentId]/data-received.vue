<script setup lang="ts">
/** What the environment sends: which signals arrive, which stopped and what each one unlocks. */
import EdgePage from "@/components/app/EdgePage.vue";
import { useTitle } from "@vueuse/core";
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { useClientNow } from "@/composables/useClientNow";
import { useEnvironmentStatus } from "@/composables/useEnvironmentStatus";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import AlertLine from "@/components/views/AlertLine.vue";
import DataReceived from "@/components/views/DataReceived.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { SILENT_AFTER_MS, ingestTone } from "#shared/environment-status";
import { formatDateTime, plural } from "@/lib/format";

const env = useEnvironmentView();
useTitle(() => `Data received · ${env.environmentName.value} · ctxflow`);

const now = useClientNow();
const { status } = useEnvironmentStatus(
  env.environmentId,
  () => env.environment.value?.status ?? null,
);
/** Silence is an alert unless the environment is Development, where it is the normal state. */
const silent = computed(() => {
  const s = status.value;
  return s !== null &&
    s !== undefined &&
    s.state === "silent" &&
    s.lastEventAt !== null &&
    ingestTone(s.state, s.kind) === "attention"
    ? s.lastEventAt
    : null;
});
const stopped = computed(() => status.value?.stopped[0] ?? null);
const rejection = computed(() => status.value?.rejection ?? null);
</script>

<template>
  <EnvironmentBoundary :env="env">
    <EdgePage>
      <ViewHeader
        title="Data received"
        :info="`What the environment sends, what stopped and what each signal unlocks. An environment with no data for over ${SILENT_AFTER_MS / 3_600_000} hours is silent.`"
      >
        <RouterLink
          :to="env.pathOf('traces')"
          class="text-sm whitespace-nowrap text-primary underline-offset-2 hover:underline"
          data-testid="data-received-traces-link"
          >View traces</RouterLink
        >
      </ViewHeader>
      <!-- One alert per screen: a rejected key outranks a silent agent, which outranks a stopped signal. A quiet ingestion is not an alert: it sends on changes only. -->
      <div
        v-if="rejection || silent || stopped"
        class="border-b border-border px-4 py-2"
      >
        <AlertLine
          v-if="rejection"
          tone="failed"
          :action="{ label: 'Keys', to: env.keysHref }"
        >
          Data rejected: key
          <strong class="font-medium">{{ rejection.keyName }}</strong>
          is
          {{
            rejection.reason === "revoked"
              ? "revoked and still in use"
              : "sent with a wrong secret"
          }}.
        </AlertLine>
        <AlertLine v-else-if="silent" tone="attention">
          No agent data since {{ formatDateTime(silent) }}.
        </AlertLine>
        <AlertLine v-else-if="stopped" tone="attention">
          {{ stopped.name }} stopped {{ plural(stopped.daysAgo, "day") }} ago;
          turns keep arriving.
        </AlertLine>
      </div>
      <DataReceived :caps="env.caps.value" :now="now" :kind="status?.kind" />
    </EdgePage>
  </EnvironmentBoundary>
</template>
