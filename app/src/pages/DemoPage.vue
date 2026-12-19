<script setup lang="ts">
/**
 * Chat demo: the demo agent in an iframe next to the spans ctxflow records from it, live. The iframe
 * talks to this page with `postMessage` (`shared/demo-agent/protocol.ts`): only messages from the
 * origin of the session are read, and only that origin receives the replies.
 */
import EdgePage from "@/components/app/EdgePage.vue";
import { useMutation, useQueryClient } from "@tanstack/vue-query";
import {
  tryOnScopeDispose,
  useEventListener,
  useMediaQuery,
  useTitle,
} from "@vueuse/core";
import { computed, ref, watch } from "vue";
import { RouterLink } from "vue-router";
import QueryState from "@/components/app/QueryState.vue";
import DemoTryButton from "@/components/demo/DemoTryButton.vue";
import LiveTracePanel from "@/components/demo/LiveTracePanel.vue";
import ErrorPage from "@/components/app/ErrorPage.vue";
import { Button } from "@/components/ui/button";
import { useActiveEnvironment } from "@/composables/useActiveEnvironment";
import { useColorMode } from "@/composables/useColorMode";
import { useDemoAgentStatus, useDemoProject } from "@/composables/useDemoAgent";
import { useOrgRole } from "@/composables/useOrgRole";
import { errorMessage, errorStatus } from "@/lib/errors";
import ViewHeader from "@/components/views/ViewHeader.vue";
import type { LiveTarget } from "@/lib/live-trace";
import {
  frameMessageSchema,
  hostMessageSchema,
  type HostMessage,
} from "#shared/demo-agent/protocol";
import {
  listProjectsQueryKey,
  openDemoAgentSessionMutation,
} from "@/generated/api/@tanstack/vue-query.gen";

useTitle("Chat demo · ctxflow");

/** How long the panel keeps polling after a turn ends, and after a pipeline starts (it has no end message). */
/** The context bar has room for the subtitle (same breakpoint as the view header actions). */
const wide = useMediaQuery("(min-width: 1280px)");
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
const openSession = useMutation(openDemoAgentSessionMutation());
/** Separate from `openSession`: a failed refresh must not replace the live iframe. */
const refreshSession = useMutation(openDemoAgentSessionMutation());
/** The session of the first call: its `embedUrl` is the iframe source and must not change. */
const session = ref<Awaited<ReturnType<typeof openSession.mutateAsync>> | null>(
  null,
);

async function start(): Promise<void> {
  try {
    session.value = await openSession.mutateAsync({});
  } catch (error) {
    // The project may be gone: read the list again so the create state shows.
    if (errorStatus(error) === 404)
      await queryClient.invalidateQueries({
        queryKey: listProjectsQueryKey(),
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

// `/demo` has no project in its route: the demo project becomes the shell's active one, so the
// sidebar (and its chat demo entry), the switcher and this page agree.
const activeEnvironment = useActiveEnvironment();
watch(
  () => [project.value?.id, session.value?.environmentId] as const,
  ([projectId, environmentId]) => {
    if (projectId !== undefined && environmentId !== undefined)
      activeEnvironment.set({ projectId, environmentId });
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
/** The trace the visitor picked in the chat; `seq` makes a repeated pick of the same trace a new one. */
const focus = ref<{ traceId: string; seq: number } | null>(null);
let focusSeq = 0;
/** Whether the agent can read the project through the MCP, as the iframe says; null until it says. */
const projectData = ref<boolean | null>(null);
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
    const next = await refreshSession.mutateAsync({});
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
  const sender = frame.value?.contentWindow ?? null;
  if (sender === null || event.source !== sender) return;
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
      follow(
        {
          kind: "trace",
          traceId: message.traceId,
          conversationId: message.conversationId,
        },
        TURN_MAX_MS,
      );
      break;
    case "ctxflow-demo/turn-ended":
      if (
        target.value?.kind === "trace" &&
        target.value.traceId === message.traceId
      )
        follow(target.value, TURN_TAIL_MS);
      break;
    case "ctxflow-demo/status":
      projectData.value = message.projectData;
      break;
    case "ctxflow-demo/focus-trace":
      focusSeq += 1;
      focus.value = { traceId: message.traceId, seq: focusSeq };
      break;
    case "ctxflow-demo/pipeline-started":
      follow({ kind: "pipeline", runRef: message.runRef }, PIPELINE_POLL_MS);
      break;
  }
});
watch(theme, (value) => send({ type: "ctxflow-demo/theme", theme: value }));
</script>

<template>
  <EdgePage class="min-w-0" data-testid="demo-page">
    <ViewHeader title="Chat demo">
      <span
        v-if="wide"
        class="truncate text-sm text-muted-foreground"
        data-testid="demo-subtitle"
        >· Trix · {{ project?.name ?? "demo" }} · Development</span
      >
      <span
        v-if="projectData !== null"
        class="ml-2 inline-flex shrink-0 items-center gap-1.5 rounded-full border px-2 py-0.5 font-mono text-[11px]"
        :class="
          projectData
            ? 'border-success/40 text-success'
            : 'border-border text-muted-foreground'
        "
        data-testid="demo-mcp-status"
        :title="
          projectData
            ? 'Trix reads this project through the ctxflow MCP server.'
            : 'Trix cannot read this project yet.'
        "
      >
        <span
          class="size-1.5 rounded-full"
          :class="projectData ? 'bg-success' : 'bg-muted-foreground/50'"
          aria-hidden="true"
        />{{ projectData ? "MCP read access" : "project link pending" }}
      </span>
    </ViewHeader>
    <Teleport v-if="project" defer to="#context-range">
      <Button variant="ghost" size="sm" as-child>
        <RouterLink
          :to="`/projects/${encodeURIComponent(project.id)}`"
          data-testid="demo-open-project"
          >Open {{ project.name }}</RouterLink
        >
      </Button>
    </Teleport>

    <QueryState
      :pending="projectsQuery.isPending.value || status.isPending.value"
      :error="projectsQuery.error.value"
      @retry="projectsQuery.refetch()"
    >
      <div
        v-if="project === undefined"
        class="flex flex-1 flex-col items-start gap-3 p-6"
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
        class="flex flex-1 flex-col items-start gap-3 p-6"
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
        class="grid min-h-0 flex-1 grid-cols-1 lg:grid-cols-[minmax(0,11fr)_minmax(360px,9fr)] lg:grid-rows-[minmax(0,1fr)]"
      >
        <iframe
          ref="frame"
          :src="session.embedUrl"
          title="Demo agent chat"
          allow="clipboard-write"
          sandbox="allow-scripts allow-same-origin allow-forms"
          class="block h-[70dvh] min-h-[520px] w-full border-0 bg-card lg:h-full lg:min-h-0"
          data-testid="demo-frame"
        />
        <LiveTracePanel
          class="min-h-[520px] border-t border-border lg:min-h-0 lg:border-t-0 lg:border-l"
          :project-id="session.projectId"
          :environment-id="session.environmentId"
          :target="target"
          :active="polling"
          :focus="focus"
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
        class="min-h-[520px] flex-1 animate-pulse bg-card motion-reduce:animate-none"
      />
    </QueryState>
  </EdgePage>
</template>
