<script setup lang="ts">
/**
 * First run, before the shell: one screen for the organization, the first project and its first
 * environment (Development preselected), then the key once with its set-up. Health, waiting for
 * the first trace, is the continuation and not a step here. `?new` keeps the organization-only form (another organization of a user
 * who already has one); invitees who arrive by the link join through `/accept-invitation`; a user who signs in
 * directly sees their pending invitations first.
 */
import { ArrowRight, Check } from "@lucide/vue";
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { useEventListener, useTitle } from "@vueuse/core";
import { RadioGroupItem, RadioGroupRoot } from "reka-ui";
import { computed, nextTick, ref, watch } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import { toast } from "vue-sonner";
import BlockingBanner from "@/components/app/BlockingBanner.vue";
import ConfirmEmailNotice from "@/components/app/ConfirmEmailNotice.vue";
import CopyId from "@/components/app/CopyId.vue";
import KeySetup from "@/components/app/KeySetup.vue";
import SetupUserMenu from "@/components/app/SetupUserMenu.vue";
import CtxflowLockup from "@/components/brand/CtxflowLockup.vue";
import CtxflowLogo from "@/components/brand/CtxflowLogo.vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useActiveEnvironment } from "@/composables/useActiveEnvironment";
import { useAnswerInvitation } from "@/composables/useAnswerInvitation";
import { useNotificationSummary } from "@/composables/useNotifications";
import {
  createApiKey,
  createDemoAgentProject,
  createOrganization as createOrganizationRequest,
  createProject,
  listEnvironments,
  listProjects,
  listUserInvitations,
} from "@/generated/api/sdk.gen";
import { isDemoProject, useDemoAgentStatus } from "@/composables/useDemoAgent";
import {
  keepQueries,
  useOrganizationChange,
} from "@/composables/useOrganizationChange";
import { usePendingOrganizations } from "@/composables/usePendingOrganizations";
import { useSession } from "@/composables/useSession";
import { slugify } from "#shared/slug";
import { DEFAULT_ENVIRONMENTS } from "#shared/tenancy";
import { errorMessage, ApiError } from "@/lib/errors";
import { environmentPath } from "@/lib/nav";
import type { NotificationItemData } from "@/lib/notification-view";
import { otlpEndpoint } from "@/lib/otlp";
import { authProvidersQueryOptions } from "@/lib/query-client";
import { randomHex } from "@/lib/utils";
import {
  getDemoAgentStatusQueryKey,
  listProjectsQueryKey,
} from "@/generated/api/@tanstack/vue-query.gen";

const route = useRoute();
const router = useRouter();
const queryClient = useQueryClient();
const afterOrganizationChange = useOrganizationChange();
const session = useSession();
const wantsNew = "new" in route.query;
// Already set up (a reload of the key screen, a second visit): `/` opens the last Health.
const leaving = ref(
  !wantsNew && session.value?.session.activeOrganizationId != null,
);
if (leaving.value) void router.replace("/");
useTitle(wantsNew ? "Create organization · ctxflow" : "Set up · ctxflow");

// The page has no bell and leads to no app page: of the notifications, only a serious advisory of the running version
// shows, and with no count of the others. The server gives it to instance admins only.
const { summary, refresh: refreshSummary } = useNotificationSummary();
useEventListener("focus", refreshSummary);
// Kept while the summary of the new organization loads: the advisory is of the instance, not of an organization.
const securityBanner = ref<NotificationItemData | null>(null);
watch(
  summary,
  (read) => {
    if (read === undefined) return;
    securityBanner.value =
      read.banner?.kind === "version.security" ? read.banner : null;
  },
  { immediate: true },
);

/** Organizations the user deleted in the last days and can still bring back. */
const { pending: pendingOrganizations } = usePendingOrganizations();

/**
 * Pending invitations to the signed-in user's own email. The server scopes the list to the
 * session user (verified email only; the client cannot pass another email). Expired ones are
 * hidden. `?new` skips it.
 */
const invitationsQuery = useQuery({
  queryKey: ["onboarding-invitations", session.value?.user.id ?? null],
  queryFn: async () => {
    const { data } = await listUserInvitations();
    const now = Date.now();
    return (data ?? []).filter((i) => new Date(i.expiresAt).getTime() > now);
  },
  enabled: !wantsNew && !leaving.value,
});
const invitations = computed(() => invitationsQuery.data.value ?? []);
// The server lists invitations only for a confirmed email: read them again once it is confirmed, the form in place.
watch(
  () => session.value?.user.emailVerified,
  (now, before) => {
    if (now === true && before === false && !wantsNew) {
      void invitationsQuery.refetch();
    }
  },
);
/**
 * The form waits for these first answers, so the invitations and the email notice never push it down. `isFetched`:
 * the notice reads a failed providers query again as it mounts, which must not take the form away.
 */
const providersQuery = useQuery(authProvidersQueryOptions());
const settled = computed(
  () => !invitationsQuery.isLoading.value && providersQuery.isFetched.value,
);
const { busy: answering, answer } = useAnswerInvitation();

/** Answers an invitation; unless it was accepted (we navigate away), the list is reloaded. */
async function answerInvitation(
  invitationId: string,
  accept: boolean,
): Promise<void> {
  const name =
    invitations.value.find((i) => i.id === invitationId)?.organizationName ??
    "the organization";
  if ((await answer(invitationId, accept, name)) !== "accepted") {
    await invitationsQuery.refetch();
  }
}

/** Organization, then (optionally) the sample project of the demo agent instead of a project and a key. */
const demoStatus = useDemoAgentStatus();
const demoOffered = computed(() => demoStatus.data.value?.enabled === true);
const demoChat = computed(() => demoStatus.data.value?.chat === true);
/** "Your own agent" is the default: it keeps the flow of an instance without a demo. */
const start = ref<"own" | "demo">("own");
const demo = computed(() => demoOffered.value && start.value === "demo");
const STEPS_OWN = ["Name", "Key"] as const;
const STEPS_DEMO = ["Name", "Demo"] as const;
const steps = computed<readonly string[]>(() =>
  demo.value ? STEPS_DEMO : STEPS_OWN,
);
const activeEnvironment = useActiveEnvironment();
const endpoint = otlpEndpoint(location.origin);

/** Arrow keys move focus in the radio group; the ARIA pattern also selects the radio they land on. */
const ARROWS = new Set(["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight"]);
let arrowing = false;
function onEnvKeydown(event: KeyboardEvent): void {
  arrowing = ARROWS.has(event.key);
}
function onEnvFocus(slug: string): void {
  if (arrowing) envSlug.value = slug;
}
function onStartFocus(value: "own" | "demo"): void {
  if (arrowing) start.value = value;
}

const orgName = ref("");
const projectName = ref("");
const envSlug = ref<string>("dev");
const pending = ref(false);

/** What the first screen already created: a retry after a failure goes on from there. */
const made = ref<{ organization: boolean; projectId: string | null }>({
  organization: false,
  projectId: null,
});
/** The key of the second screen; the secret lives only in this ref. */
const created = ref<{
  secret: string;
  slug: string;
  projectId: string;
  environmentId: string;
} | null>(null);
const step = computed(() => (created.value === null ? 0 : 1));
/** The page title: it takes focus when the key screen replaces the form, so the change is announced. */
const heading = ref<HTMLElement | null>(null);
watch(created, async (key) => {
  if (key === null) return;
  await nextTick();
  heading.value?.focus();
});

/** The email notice left with the focus in it: to the title, or to the name field of `?new`, which shows none. */
function focusAfterNotice(): void {
  (heading.value ?? document.getElementById("org-name"))?.focus();
}

const canSubmit = computed(
  () =>
    slugify(orgName.value) !== "" &&
    (wantsNew || demo.value || slugify(projectName.value) !== "") &&
    !pending.value,
);

/** Creates the organization (slug unique across organizations: a short random suffix). */
async function createOrganization(): Promise<boolean> {
  const { error } = await createOrganizationRequest({
    body: {
      name: orgName.value.trim(),
      slug: `${slugify(orgName.value)}-${randomHex(4)}`,
    },
  });
  if (error) {
    toast.error(errorMessage(error, "Could not create the organization."));
    return false;
  }
  // The instance-level demo status does not depend on the organization: keep it, or the form flickers.
  await afterOrganizationChange(keepQueries(getDemoAgentStatusQueryKey()));
  return true;
}

async function submitOrganization(): Promise<void> {
  if (!canSubmit.value) return;
  pending.value = true;
  if (await createOrganization()) await router.push("/projects");
  else pending.value = false;
}

/** Creates the demo agent project; when it already exists (a retry), takes the existing one (no environment id then). */
async function createDemoProject(): Promise<{
  projectId: string;
  environmentId: string | null;
}> {
  try {
    const created = (await createDemoAgentProject({ throwOnError: true })).data;
    return {
      projectId: created.project.id,
      environmentId: created.environmentId,
    };
  } catch (e) {
    if (!(e instanceof ApiError) || e.code !== "CONFLICT") throw e;
    const projects = (await listProjects({ throwOnError: true })).data;
    const existing = projects.find((p) => isDemoProject(p));
    if (existing === undefined) throw e;
    return { projectId: existing.id, environmentId: null };
  }
}

/** Organization, the demo project, then the chat (or its Development environment without chat). */
async function setUpDemo(chat: boolean): Promise<void> {
  let environmentId: string | null = null;
  if (made.value.projectId === null) {
    const demo = await createDemoProject();
    made.value.projectId = demo.projectId;
    environmentId = demo.environmentId;
  }
  const projectId = made.value.projectId;
  if (environmentId === null) {
    const environments = (
      await listEnvironments({ path: { projectId }, throwOnError: true })
    ).data;
    const env = environments.find((e) => e.slug === "dev");
    if (env === undefined) throw new Error("The environment was not created.");
    environmentId = env.id;
  }
  activeEnvironment.set({ projectId, environmentId });
  await queryClient.invalidateQueries({ queryKey: listProjectsQueryKey() });
  await router.push(chat ? "/demo" : environmentPath(projectId, environmentId));
}

/** Organization, project, then a key in the chosen environment (or the demo project). */
async function submitSetUp(): Promise<void> {
  if (!canSubmit.value) return;
  // Decided once: the form state can reset while the organization is created.
  const useDemo = demo.value;
  const chat = demoChat.value;
  pending.value = true;
  try {
    if (!made.value.organization) {
      if (!(await createOrganization())) return;
      made.value.organization = true;
    }
    if (useDemo) {
      await setUpDemo(chat);
      return;
    }
    if (made.value.projectId === null) {
      const project = (
        await createProject({
          body: { name: projectName.value },
          throwOnError: true,
        })
      ).data;
      made.value.projectId = project.id;
    }
    const projectId = made.value.projectId;
    const environments = (
      await listEnvironments({ path: { projectId }, throwOnError: true })
    ).data;
    const env = environments.find((e) => e.slug === envSlug.value);
    if (env === undefined) throw new Error("The environment was not created.");
    const key = (
      await createApiKey({
        path: { projectId, environmentId: env.id },
        body: { name: `${env.slug}-key` },
        throwOnError: true,
      })
    ).data;
    activeEnvironment.set({ projectId, environmentId: env.id });
    await queryClient.invalidateQueries({ queryKey: listProjectsQueryKey() });
    created.value = {
      secret: key.secret,
      slug: env.slug,
      projectId,
      environmentId: env.id,
    };
  } catch (e) {
    toast.error(errorMessage(e, "Could not finish the set-up."));
  } finally {
    pending.value = false;
  }
}
</script>

<template>
  <!-- Over the padding of the auth layout, so the banner is as wide as the window. -->
  <div class="-mx-4 flex min-w-0 flex-1 flex-col self-stretch">
    <BlockingBanner v-if="securityBanner" :item="securityBanner" :more="0" />
    <!-- In the flow, under the banner, so it covers neither the banners nor the card. -->
    <div v-if="!leaving" class="flex justify-end px-2 pt-2">
      <SetupUserMenu />
    </div>
    <div class="flex flex-1 items-center justify-center px-4">
      <div
        v-if="!leaving && settled && wantsNew"
        data-testid="onboarding-form"
        class="w-full max-w-sm rounded-xl border border-border bg-card p-8 shadow-[0_18px_48px_rgba(0,0,0,.55)]"
      >
        <div class="mb-8 flex flex-col items-center gap-4">
          <CtxflowLockup :size="22" />
          <p class="text-center text-sm text-muted-foreground">
            Create your organization. Projects, members and keys live inside it.
          </p>
        </div>
        <ConfirmEmailNotice class="mb-4" @dismissed="focusAfterNotice" />
        <form class="space-y-3" @submit.prevent="submitOrganization">
          <Label for="org-name" class="sr-only">Organization name</Label>
          <Input
            id="org-name"
            v-model="orgName"
            placeholder="Acme Inc."
            autocomplete="organization"
            data-testid="org-name"
            :disabled="pending"
          />
          <Button
            type="submit"
            class="w-full"
            data-testid="org-create"
            :disabled="!canSubmit"
          >
            Create organization
          </Button>
        </form>
        <p class="mt-6 text-center text-xs">
          <RouterLink
            to="/projects"
            class="text-muted-foreground hover:underline"
            >Cancel</RouterLink
          >
        </p>
      </div>

      <section
        v-else-if="!leaving && settled"
        :class="[
          'my-6 flex w-full flex-col gap-6 rounded-xl border border-border bg-card p-6 sm:my-10 sm:p-8',
          step === 0 ? 'max-w-md' : 'max-w-xl',
        ]"
        data-testid="first-run"
      >
        <div class="flex items-center justify-between">
          <CtxflowLogo :size="32" />
          <ol
            class="flex items-center gap-1.5 text-xs text-muted-foreground"
            aria-label="Set-up steps"
            data-testid="first-run-steps"
          >
            <li
              v-for="(label, i) in steps"
              :key="label"
              :aria-current="step === i ? 'step' : undefined"
              class="inline-flex items-center gap-1.5"
            >
              <span
                v-if="i > 0"
                class="h-px w-3 bg-border"
                aria-hidden="true"
              />
              <span
                :class="[
                  'inline-flex size-5 items-center justify-center rounded-full border text-[11px]',
                  step > i
                    ? 'border-success bg-success/15 text-success'
                    : step === i
                      ? 'border-primary text-primary'
                      : 'border-border',
                ]"
                ><Check v-if="step > i" class="size-3" /><template v-else>{{
                  i + 1
                }}</template></span
              >
              <span class="sr-only sm:not-sr-only">{{ label }}</span>
            </li>
          </ol>
        </div>

        <h1
          ref="heading"
          tabindex="-1"
          class="text-2xl font-semibold tracking-[-0.02em] outline-none"
          data-testid="first-run-title"
        >
          {{ created === null ? "Set up" : "Your key" }}
        </h1>

        <div
          v-if="created === null && invitations.length"
          class="flex flex-col gap-3 rounded-lg border border-primary/40 px-4 py-3 text-sm"
          data-testid="onboarding-invitations"
        >
          <h2 class="font-medium">You have been invited</h2>
          <ul class="flex flex-col gap-3">
            <li
              v-for="i in invitations"
              :key="i.id"
              class="flex flex-col gap-2"
              :data-testid="`onboarding-invitation-${i.id}`"
            >
              <span
                >You were invited to
                <span class="font-medium">{{ i.organizationName }}</span> as
                <span class="font-mono">{{ i.role }}</span>.</span
              >
              <div class="flex gap-2">
                <Button
                  size="sm"
                  :aria-label="`Accept the invitation to ${i.organizationName}`"
                  :data-testid="`onboarding-invitation-accept-${i.id}`"
                  :disabled="answering !== null"
                  @click="answerInvitation(i.id, true)"
                  >Accept</Button
                >
                <Button
                  size="sm"
                  variant="outline"
                  :aria-label="`Decline the invitation to ${i.organizationName}`"
                  :data-testid="`onboarding-invitation-decline-${i.id}`"
                  :disabled="answering !== null"
                  @click="answerInvitation(i.id, false)"
                  >Decline</Button
                >
              </div>
            </li>
          </ul>
          <p class="text-muted-foreground">
            Or set up a separate organization below.
          </p>
        </div>

        <div
          v-if="created === null && pendingOrganizations.length"
          class="flex flex-col gap-2 rounded-lg border border-border px-4 py-3 text-sm"
          data-testid="onboarding-pending"
        >
          <h2 class="font-medium">Pending deletion</h2>
          <ul class="flex flex-col gap-1">
            <li v-for="o in pendingOrganizations" :key="o.id">
              <RouterLink
                :to="`/pending-organization/${encodeURIComponent(o.id)}`"
                class="text-primary underline-offset-4 hover:underline"
                :data-testid="`onboarding-pending-${o.id}`"
                >{{ o.name }}: cancel its deletion</RouterLink
              >
            </li>
          </ul>
        </div>

        <ConfirmEmailNotice
          v-if="created === null"
          @dismissed="focusAfterNotice"
        />

        <form
          v-if="created === null"
          class="flex flex-col gap-6"
          @submit.prevent="submitSetUp"
        >
          <div class="flex flex-col gap-4">
            <div class="flex flex-col gap-2">
              <Label for="fr-org">Organization</Label>
              <Input
                id="fr-org"
                v-model="orgName"
                placeholder="Acme Inc."
                autocomplete="organization"
                data-testid="org-name"
                :disabled="pending || made.organization"
              />
            </div>
            <div v-if="demoOffered" class="flex flex-col gap-2">
              <span id="fr-start" class="text-sm font-medium">Start with</span>
              <RadioGroupRoot
                v-model="start"
                class="grid gap-2 sm:grid-cols-2"
                aria-labelledby="fr-start"
                :disabled="pending || made.projectId !== null"
                data-testid="first-run-start"
                @keydown.capture="onEnvKeydown"
                @keyup="arrowing = false"
              >
                <RadioGroupItem
                  value="demo"
                  data-testid="first-run-demo"
                  class="flex flex-col gap-1 rounded-md border border-border p-3 text-left transition-colors hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none data-[state=checked]:border-primary"
                  @focus="onStartFocus('demo')"
                >
                  <span class="text-sm font-medium">A demo project</span>
                  <span class="text-xs text-muted-foreground">{{
                    demoChat
                      ? "A ready RAG agent you can chat with. Watch ctxflow record it live."
                      : "Sample traces of a RAG agent: pipelines, conversations, retrieved chunks."
                  }}</span>
                </RadioGroupItem>
                <RadioGroupItem
                  value="own"
                  data-testid="first-run-own"
                  class="flex flex-col gap-1 rounded-md border border-border p-3 text-left transition-colors hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none data-[state=checked]:border-primary"
                  @focus="onStartFocus('own')"
                >
                  <span class="text-sm font-medium">Your own agent</span>
                  <span class="text-xs text-muted-foreground"
                    >Create a project and get a key to send your traces.</span
                  >
                </RadioGroupItem>
              </RadioGroupRoot>
            </div>
            <p
              v-if="demo"
              class="flex items-start gap-2 text-sm text-muted-foreground"
              aria-live="polite"
              data-testid="first-run-demo-hint"
            >
              <span
                :class="[
                  'mt-1.5 size-2 shrink-0 rounded-full',
                  demoChat ? 'bg-success' : 'bg-warning',
                ]"
                aria-hidden="true"
              />
              {{
                demoChat
                  ? "We create a demo project with sample data and open Chat demo."
                  : "We create a demo project with sample data. Live chat is off on this instance."
              }}
            </p>
            <div v-if="!demo" class="flex flex-col gap-2">
              <Label for="fr-project">Project</Label>
              <Input
                id="fr-project"
                v-model="projectName"
                placeholder="Support agent"
                data-testid="project-name"
                :disabled="pending || made.projectId !== null"
              />
            </div>
            <div v-if="!demo" class="flex flex-col gap-2">
              <span id="fr-env" class="text-sm font-medium"
                >First environment</span
              >
              <RadioGroupRoot
                v-model="envSlug"
                class="grid grid-cols-3 gap-1 rounded-md border border-border p-1"
                aria-labelledby="fr-env"
                :disabled="pending"
                data-testid="first-env"
                @keydown.capture="onEnvKeydown"
                @keyup="arrowing = false"
              >
                <RadioGroupItem
                  v-for="e in DEFAULT_ENVIRONMENTS"
                  :key="e.slug"
                  :value="e.slug"
                  :data-testid="`first-env-${e.slug}`"
                  class="truncate rounded px-1 py-1.5 text-[13px] text-muted-foreground transition-colors hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none data-[state=checked]:bg-primary data-[state=checked]:text-primary-foreground sm:px-2 sm:text-sm"
                  @focus="onEnvFocus(e.slug)"
                >
                  {{ e.name }}
                </RadioGroupItem>
              </RadioGroupRoot>
            </div>
          </div>
          <Button
            type="submit"
            size="lg"
            data-testid="first-run-create"
            :disabled="!canSubmit"
            >{{
              !demo
                ? "Create and get a key"
                : demoChat
                  ? "Create and open the demo"
                  : "Create and explore"
            }}<ArrowRight
          /></Button>
        </form>

        <template v-else>
          <div class="flex flex-col gap-1.5 text-sm">
            <span class="text-muted-foreground">Endpoint</span>
            <CopyId :value="endpoint" label="endpoint" testid="fr-endpoint" />
          </div>
          <KeySetup :secret="created.secret" :slug="created.slug" />
          <Button as-child size="lg"
            ><RouterLink
              :to="environmentPath(created.projectId, created.environmentId)"
              data-testid="first-run-health"
              >Open Health<ArrowRight /></RouterLink
          ></Button>
        </template>
      </section>
    </div>
  </div>
</template>
