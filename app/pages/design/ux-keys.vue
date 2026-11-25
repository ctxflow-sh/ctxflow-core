<script setup lang="ts">
/**
 * Mockup (UX pass, phase 3, M9): Keys inside the environment with Rotate (create new → show once
 * with copy → revoke old now or later), the project page reduced to its environments with one
 * status line each, and the first run after sign-up (organization and project in one form →
 * the key once → Health waiting). `?state=` picks the screen.
 */
import { ArrowRight, BookOpen, Check, ChevronRight, Plus } from "@lucide/vue";
import CopyId from "@/components/app/CopyId.vue";
import CtxflowLogo from "@/components/brand/CtxflowLogo.vue";
import IngestStatus from "@/components/design/ux/IngestStatus.vue";
import KeyRows from "@/components/design/ux/KeyRows.vue";
import MockupBar from "@/components/design/ux/MockupBar.vue";
import SecretOnce from "@/components/design/ux/SecretOnce.vue";
import UxShell from "@/components/design/ux/UxShell.vue";
import AlertLine from "@/components/design/ux/AlertLine.vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { DEFAULT_ENVIRONMENTS } from "~~/shared/tenancy";
import {
  ENDPOINT,
  ENVIRONMENTS,
  KEYS,
  KEYS_SCENARIOS,
  KEY_LISTS,
  NEW_SECRET,
  PROJECT,
  SCENARIOS,
  withStatus,
  type KeysScenario,
} from "@/design/ux-p3";

definePageMeta({ layout: false });

const param = useQueryParam();
const state = computed<KeysScenario>(
  () => KEYS_SCENARIOS.find((s) => s === param("state")) ?? "keys",
);
useHead({
  title: () =>
    `${state.value === "project" ? "Project" : state.value.startsWith("first") ? "Set up" : "Keys"} · UX phase 3 · ctxflow`,
});

const STATES = computed(() =>
  KEYS_SCENARIOS.map((s) => ({
    label: s,
    to: { query: { state: s } },
    current: s === state.value,
  })),
);

const keys = computed(() =>
  state.value === "rejected"
    ? KEY_LISTS.rejected
    : state.value === "rotated"
      ? KEY_LISTS.rotated
      : KEY_LISTS.keys,
);
const environments = computed(() =>
  state.value === "rejected"
    ? withStatus(SCENARIOS.rejected.status)
    : ENVIRONMENTS,
);
const shell = computed(
  () => state.value !== "first-run" && state.value !== "first-key",
);
const dialog = computed(
  () => state.value === "rotate" || state.value === "rotate-copy",
);
const rejectedKey = computed(() => SCENARIOS.rejected.status.rejection);

/** First run: Development is preselected, the other default environments are one click away. */
const firstEnv = ref<string>("dev");
</script>

<template>
  <div
    class="[--muted-foreground:#4b545d] dark:[--muted-foreground:#b4bac3]"
    data-proposed-token="muted-foreground"
  >
    <UxShell
      v-if="shell"
      :active="state === 'project' ? 'projects' : 'keys'"
      :environments="environments"
      :environment="state === 'project' ? null : undefined"
    >
      <template #mockup>
        <MockupBar :states="STATES" :phase="3" />
      </template>

      <!-- Project page: environments with one status line each. -->
      <div
        v-if="state === 'project'"
        class="mx-auto flex max-w-3xl flex-col gap-4"
      >
        <div class="flex items-center gap-2">
          <h1
            class="text-2xl font-semibold tracking-[-0.02em]"
            data-testid="view-title"
          >
            {{ PROJECT.name }}
          </h1>
          <InfoPopover label="project ids" testid="project-ids">
            <p class="text-xs text-muted-foreground">Project id</p>
            <CopyId
              :value="PROJECT.id"
              label="project id"
              testid="project-id"
            />
            <p class="text-xs text-muted-foreground">Endpoint</p>
            <CopyId
              :value="ENDPOINT"
              label="endpoint"
              testid="project-endpoint"
            />
          </InfoPopover>
          <Button
            variant="outline"
            size="sm"
            class="ml-auto"
            data-testid="env-new"
            ><Plus />Environment</Button
          >
        </div>
        <ul
          class="divide-y divide-border rounded-lg border border-border bg-card"
          data-testid="project-environments"
        >
          <li v-for="e in environments" :key="e.id">
            <NuxtLink
              :to="
                e.status.state === 'no_key'
                  ? '/design/ux-keys'
                  : '/design/ux-health'
              "
              class="group grid grid-cols-[minmax(0,1fr)_auto_1rem] items-center gap-3 px-4 py-3.5 transition-colors hover:bg-accent/30 sm:grid-cols-[10rem_minmax(0,1fr)_5rem_1rem] sm:px-5"
              :data-testid="`project-env-${e.slug}`"
            >
              <span class="font-medium">{{ e.name }}</span>
              <IngestStatus
                :status="e.status"
                keys-to="/design/ux-keys"
                linkless
                class="justify-self-end sm:justify-self-start"
              />
              <span
                class="hidden text-sm text-muted-foreground tabular-nums sm:inline"
                >{{
                  e.status.activeKeys === 1
                    ? "1 key"
                    : `${e.status.activeKeys} keys`
                }}</span
              >
              <ChevronRight
                class="size-4 text-muted-foreground group-hover:text-primary"
                aria-hidden="true"
              />
            </NuxtLink>
          </li>
        </ul>
      </div>

      <!-- Keys of the environment. -->
      <div v-else class="mx-auto flex max-w-4xl flex-col gap-4">
        <div class="flex items-center gap-2">
          <h1
            class="text-2xl font-semibold tracking-[-0.02em]"
            data-testid="view-title"
          >
            Keys
          </h1>
          <Button size="sm" class="ml-auto" data-testid="key-create"
            ><Plus />Create key</Button
          >
        </div>
        <p
          class="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-muted-foreground"
          data-testid="keys-endpoint"
        >
          Endpoint
          <CopyId :value="ENDPOINT" label="endpoint" testid="endpoint" />
        </p>
        <AlertLine
          v-if="state === 'rejected' && rejectedKey"
          tone="failed"
          :action="{ label: 'Rotate', to: { query: { state: 'rotate' } } }"
        >
          The collector still sends
          <strong class="font-medium">{{ rejectedKey.keyName }}</strong>, which
          is revoked.
        </AlertLine>
        <KeyRows
          :keys="keys"
          @rotate="navigateTo({ query: { state: 'rotate' } })"
        />
      </div>

      <Dialog
        :open="dialog"
        @update:open="
          (o: boolean) => !o && navigateTo({ query: { state: 'keys' } })
        "
      >
        <DialogContent class="sm:max-w-lg" data-testid="rotate-dialog">
          <template v-if="state === 'rotate'">
            <DialogHeader>
              <DialogTitle>Rotate {{ KEYS.inUse.name }}</DialogTitle>
              <DialogDescription>
                The old key keeps working until you revoke it.
              </DialogDescription>
            </DialogHeader>
            <div class="flex flex-col gap-2">
              <Label for="rotate-name">New key name</Label>
              <Input id="rotate-name" :model-value="KEYS.rotated.name" />
            </div>
            <DialogFooter>
              <Button
                variant="ghost"
                @click="navigateTo({ query: { state: 'keys' } })"
                >Cancel</Button
              >
              <Button
                data-testid="rotate-create"
                @click="navigateTo({ query: { state: 'rotate-copy' } })"
                >Create new key</Button
              >
            </DialogFooter>
          </template>
          <template v-else>
            <DialogHeader>
              <DialogTitle>Copy {{ KEYS.rotated.name }}</DialogTitle>
              <DialogDescription>
                Put it in the collector as
                <code class="font-mono text-xs">CTXFLOW_API_KEY</code>.
              </DialogDescription>
            </DialogHeader>
            <SecretOnce :secret="NEW_SECRET" />
            <div
              class="flex flex-col gap-3 rounded-md border border-border p-3 sm:flex-row sm:items-center"
              data-testid="rotate-revoke"
            >
              <p class="flex-1 text-sm">
                Revoke
                <strong class="font-medium">{{ KEYS.inUse.name }}</strong>?
              </p>
              <div class="flex gap-2">
                <Button
                  variant="outline"
                  size="sm"
                  data-testid="rotate-later"
                  @click="navigateTo({ query: { state: 'rotated' } })"
                  >Later</Button
                >
                <Button
                  variant="destructive"
                  size="sm"
                  data-testid="rotate-revoke-now"
                  >Revoke now</Button
                >
              </div>
            </div>
          </template>
        </DialogContent>
      </Dialog>
    </UxShell>

    <!-- First run: no shell yet, two screens before Health. -->
    <div
      v-else
      class="flex min-h-svh flex-col items-center bg-background px-4 py-6 sm:py-10"
    >
      <div class="w-full max-w-md">
        <MockupBar :states="STATES" :phase="3" />
      </div>
      <section
        class="mt-4 flex w-full max-w-md flex-col gap-6 rounded-xl border border-border bg-card p-6 sm:mt-10 sm:p-8"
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
              v-for="(step, i) in ['Name', 'Key', 'First trace']"
              :key="step"
              :aria-current="
                (state === 'first-run' ? 0 : 1) === i ? 'step' : undefined
              "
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
                  (state === 'first-run' ? 0 : 1) > i
                    ? 'border-success bg-success/15 text-success'
                    : (state === 'first-run' ? 0 : 1) === i
                      ? 'border-primary text-primary'
                      : 'border-border',
                ]"
                ><Check
                  v-if="(state === 'first-run' ? 0 : 1) > i"
                  class="size-3"
                /><template v-else>{{ i + 1 }}</template></span
              >
              <span class="sr-only sm:not-sr-only">{{ step }}</span>
            </li>
          </ol>
        </div>

        <template v-if="state === 'first-run'">
          <h1 class="text-2xl font-semibold tracking-[-0.02em]">Set up</h1>
          <div class="flex flex-col gap-4">
            <div class="flex flex-col gap-2">
              <Label for="fr-org">Organization</Label>
              <Input id="fr-org" model-value="Acme Bank" />
            </div>
            <div class="flex flex-col gap-2">
              <Label for="fr-project">Project</Label>
              <Input id="fr-project" model-value="Support agent" />
            </div>
            <div class="flex flex-col gap-2">
              <span class="text-sm font-medium">First environment</span>
              <div
                class="grid grid-cols-3 gap-1 rounded-md border border-border p-1"
                role="radiogroup"
                aria-label="First environment"
              >
                <button
                  v-for="e in DEFAULT_ENVIRONMENTS"
                  :key="e.slug"
                  type="button"
                  role="radio"
                  :aria-checked="firstEnv === e.slug"
                  :class="[
                    'truncate rounded px-1 py-1.5 text-[13px] transition-colors sm:px-2 sm:text-sm',
                    firstEnv === e.slug
                      ? 'bg-primary text-primary-foreground'
                      : 'text-muted-foreground hover:bg-accent',
                  ]"
                  @click="firstEnv = e.slug"
                >
                  {{ e.name }}
                </button>
              </div>
            </div>
          </div>
          <Button
            size="lg"
            data-testid="first-run-create"
            @click="navigateTo({ query: { state: 'first-key' } })"
            >Create and get a key<ArrowRight
          /></Button>
        </template>

        <template v-else>
          <h1 class="text-2xl font-semibold tracking-[-0.02em]">Your key</h1>
          <SecretOnce :secret="NEW_SECRET" />
          <div class="flex flex-col gap-1.5 text-sm">
            <span class="text-muted-foreground">Endpoint</span>
            <CopyId :value="ENDPOINT" label="endpoint" testid="fr-endpoint" />
          </div>
          <p class="flex items-center gap-1.5 text-sm text-muted-foreground">
            <BookOpen class="size-3.5" aria-hidden="true" />
            Collector set-up in the
            <a
              href="/docs/quickstart"
              class="text-primary underline-offset-2 hover:underline"
              >quickstart</a
            >
          </p>
          <Button as-child size="lg"
            ><NuxtLink
              to="/design/ux-health?state=waiting"
              data-testid="first-run-health"
              >Open Health<ArrowRight /></NuxtLink
          ></Button>
        </template>
      </section>
    </div>
  </div>
</template>
