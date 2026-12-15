<script setup lang="ts">
/**
 * Chat demo: the demo agent in an iframe next to the spans ctxflow records from it, live. The iframe
 * talks to this page with `postMessage` (`shared/demo-agent/protocol.ts`): only messages from the
 * origin of the session are read, and only that origin receives the replies.
 */
import { useMutation, useQueryClient } from "@tanstack/vue-query";
import { tryOnScopeDispose, useEventListener, useTitle } from "@vueuse/core";
import { computed, ref, watch } from "vue";
import { RouterLink } from "vue-router";
import QueryState from "@/components/app/QueryState.vue";
import DemoTryButton from "@/components/demo/DemoTryButton.vue";
import LiveTracePanel from "@/components/demo/LiveTracePanel.vue";
import ErrorPage from "@/components/app/ErrorPage.vue";
import { Button } from "@/components/ui/button";
import { useColorMode } from "@/composables/useColorMode";
import { useDemoAgentStatus, useDemoProject } from "@/composables/useDemoAgent";
import { useOrgRole } from "@/composables/useOrgRole";
import { errorMessage, errorStatus } from "@/lib/errors";
import type { LiveTarget } from "@/lib/live-trace";
import { orpc } from "@/lib/orpc";
import {
  frameMessageSchema,
  hostMessageSchema,
  type HostMessage,
} from "#shared/demo-agent/protocol";

useTitle("Chat demo · ctxflow");

/** How long the panel keeps polling after a turn ends, and after a pipeline starts (it has no end message). */
const TURN_TAIL_MS = 5000;
const PIPELINE_POLL_MS = 60_000;
/** Longest poll after a turn starts without a `turn-ended`, and the least time between token refreshes. */
const TURN_MAX_MS = 120_000;
const TOKEN_MIN_INTERVAL_MS = 10_000;

const { can } = useOrgRole();
const status = useDemoAgentStatus();
const { query: projectsQuery, project } = useDemoProject();
const { resolved: theme } = useColorMode();

const queryClient = useQueryClient();
const openSession = useMutation(orpc.demoAgent.session.mutationOptions());
/** Separate from `openSession`: a failed refresh must not replace the live iframe. */
const refreshSession = useMutation(orpc.demoAgent.session.mutationOptions());
/** The session of the first call: its `embedUrl` is the iframe source and must not change. */
const session = ref<Awaited<ReturnType<typeof openSession.mutateAsync>> | null>(
  null,
);

async function start(): Promise<void> {
  try {
    session.value = await openSession.mutateAsync();
  } catch (error) {
    // The project may be gone: read the list again so the create state shows.
    if (errorStatus(error) === 404)
      await queryClient.invalidateQueries({
        queryKey: orpc.projects.list.key(),
      });
  }
}
// The session opens once the demo project is known to exist and the service can chat.
const ready = computed(
  () => project.value !== undefined && status.data.value?.chat === true,
);
watch(
  ready,
  (value) => {
    if (value && session.value === null && !openSession.isPending.value)
      void start();
  },
  { immediate: true },
);

/** A 404 of the session: the demo is off or cannot chat (a gone project shows the create state). */
const sessionNotFound = computed(
  () =>
    openSession.error.value !== null &&
    errorStatus(openSession.error.value) === 404,
);

/** Fails closed: a session whose origin is this app's own would give the frame our privileges. */
const sessionSafe = computed(
  () =>
    session.value !== null && session.value.origin !== window.location.origin,
);

const frame = ref<HTMLIFrameElement | null>(null);

/** Sends a message to the iframe, to the origin of the session and no other. */
function send(message: HostMessage): void {
  const current = session.value;
  const target = frame.value?.contentWindow;
  if (current === null || !target || !sessionSafe.value) return;
  target.postMessage(hostMessageSchema.parse(message), current.origin);
}

const target = ref<LiveTarget | null>(null);
const polling = ref(false);
let stopTimer: ReturnType<typeof setTimeout> | undefined;
let lastRefreshAt = 0;

function follow(next: LiveTarget, tailMs: number | null): void {
  clearTimeout(stopTimer);
  target.value = next;
  polling.value = true;
  if (tailMs !== null)
    stopTimer = setTimeout(() => (polling.value = false), tailMs);
}
tryOnScopeDispose(() => clearTimeout(stopTimer));

/** Sends a fresh token to the iframe; ignored while a refresh is pending or within the minimum interval. */
async function refreshToken(): Promise<void> {
  const now = Date.now();
  if (
    refreshSession.isPending.value ||
    now - lastRefreshAt < TOKEN_MIN_INTERVAL_MS
  )
    return;
  lastRefreshAt = now;
  try {
    const next = await refreshSession.mutateAsync();
    send({
      type: "ctxflow-demo/token",
      token: next.token,
      expiresAt: new Date(next.expiresAt).toISOString(),
    });
  } catch {
    /* The iframe asks again when it needs the token. */
  }
}

useEventListener(window, "message", (event: MessageEvent<unknown>) => {
  const current = session.value;
  if (current === null || event.origin !== current.origin) return;
  if (event.source !== frame.value?.contentWindow) return;
  const parsed = frameMessageSchema.safeParse(event.data);
  if (!parsed.success) return;
  const message = parsed.data;
  switch (message.type) {
    case "ctxflow-demo/ready":
      send({ type: "ctxflow-demo/theme", theme: theme.value });
      break;
    case "ctxflow-demo/token-request":
      void refreshToken();
      break;
    case "ctxflow-demo/turn-started":
      follow({ kind: "trace", traceId: message.traceId }, TURN_MAX_MS);
      break;
    case "ctxflow-demo/turn-ended":
      if (
        target.value?.kind === "trace" &&
        target.value.traceId === message.traceId
      )
        follow(target.value, TURN_TAIL_MS);
      break;
    case "ctxflow-demo/pipeline-started":
      follow({ kind: "pipeline", runRef: message.runRef }, PIPELINE_POLL_MS);
      break;
  }
});
watch(theme, (value) => send({ type: "ctxflow-demo/theme", theme: value }));
</script>

<template>
  <section
    class="flex h-[max(32.5rem,calc(100dvh-3.5rem-2rem))] flex-col gap-4 sm:h-[max(32.5rem,calc(100dvh-3.5rem-4rem))] max-[1099px]:h-auto"
    data-testid="demo-page"
  >
    <div class="flex shrink-0 items-start justify-between gap-4">
      <div>
        <h1 class="text-2xl font-semibold tracking-[-0.02em]">Chat demo</h1>
        <p class="text-sm text-muted-foreground">
          Project demo-agent · Development. Everything here is real ctxflow
          data.
        </p>
      </div>
      <Button v-if="project" variant="ghost" size="sm" as-child>
        <RouterLink
          :to="`/projects/${encodeURIComponent(project.id)}`"
          data-testid="demo-open-project"
          >Open demo-agent</RouterLink
        >
      </Button>
    </div>

    <QueryState
      :pending="projectsQuery.isPending.value || status.isPending.value"
      :error="projectsQuery.error.value"
      @retry="projectsQuery.refetch()"
    >
      <div
        v-if="project === undefined"
        class="flex flex-col items-start gap-3 rounded-xl border border-border bg-card p-6"
        data-testid="demo-empty"
      >
        <p class="text-sm text-muted-foreground">
          This organization has no demo project yet.
        </p>
        <DemoTryButton
          v-if="
            status.data.value?.enabled === true && can({ project: ['create'] })
          "
        />
      </div>
      <ErrorPage
        v-else-if="status.data.value?.chat !== true || sessionNotFound"
        inline
        :status-code="404"
        message="The chat demo is not available on this instance."
      />
      <div
        v-else-if="openSession.error.value !== null && session === null"
        class="flex flex-col items-start gap-3 rounded-xl border border-border bg-card p-6"
        role="alert"
        data-testid="demo-unavailable"
      >
        <h2 class="text-sm font-semibold">Demo unavailable</h2>
        <p class="text-sm text-muted-foreground">
          {{
            errorMessage(
              openSession.error.value,
              "The demo service cannot be reached.",
            )
          }}
        </p>
        <Button
          variant="outline"
          size="sm"
          data-testid="demo-retry"
          @click="start()"
          >Retry</Button
        >
      </div>
      <div
        v-else-if="session !== null && sessionSafe"
        class="grid min-h-0 flex-1 grid-cols-1 gap-4 min-[1100px]:grid-cols-[minmax(0,3fr)_minmax(360px,2fr)]"
      >
        <iframe
          ref="frame"
          :src="session.embedUrl"
          title="Demo agent chat"
          allow="clipboard-write"
          sandbox="allow-scripts allow-same-origin allow-forms"
          class="h-[70dvh] min-h-[520px] w-full rounded-xl border border-border bg-card min-[1100px]:h-full min-[1100px]:min-h-0"
          data-testid="demo-frame"
        />
        <LiveTracePanel
          class="h-[520px] min-[1100px]:h-full min-[1100px]:min-h-0"
          :project-id="session.projectId"
          :environment-id="session.environmentId"
          :target="target"
          :active="polling"
        />
      </div>
      <ErrorPage
        v-else-if="session !== null"
        inline
        :status-code="404"
        message="The chat demo is not available on this instance."
      />
      <div
        v-else
        class="min-h-[520px] flex-1 animate-pulse rounded-xl border border-border bg-card motion-reduce:animate-none"
      />
    </QueryState>
  </section>
</template>
