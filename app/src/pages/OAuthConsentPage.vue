<script setup lang="ts">
/**
 * Consent of an app that asks to use ctxflow as the user (OAuth 2.1 authorization code flow). The
 * authorization server sends the browser here with the signed request in the query: first to choose
 * the organization (a user of several), then to approve. One screen does both: the user picks the
 * organization, reads what the app can do, and approves or denies. Needs a session (the guard).
 */
import { AppWindow, Loader2Icon } from "@lucide/vue";
import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref } from "vue";
import { RouterLink, useRoute } from "vue-router";
import { toast } from "vue-sonner";
import OAuthOriginBadge from "@/components/app/OAuthOriginBadge.vue";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { setActiveOrganization } from "@/generated/api/sdk.gen";
import { useSession } from "@/composables/useSession";
import { errorMessage, isNotFound } from "@/lib/errors";
import {
  approveConsent,
  denyConsent,
  isApprovalStep,
} from "@/lib/oauth-consent";
import { getOAuthConsentClientOptions } from "@/generated/api/@tanstack/vue-query.gen";

useTitle("Connect an app · ctxflow");

const route = useRoute();
const session = useSession();

/** The request of the app, as the authorization server wrote it in the address. */
function queryText(name: string): string | undefined {
  const value = route.query[name];
  return typeof value === "string" && value !== "" ? value : undefined;
}
const clientId = queryText("client_id");
const redirectUri = queryText("redirect_uri");
/** The app asks for the REST API (scope `api`), not for the MCP server. */
const asksApi = queryText("scope")?.split(" ").includes("api") === true;

const clientQuery = useQuery({
  ...getOAuthConsentClientOptions({
    query: { clientId: clientId ?? "", redirectUri },
  }),
  enabled: clientId !== undefined,
  retry: false,
});
const client = computed(() => clientQuery.data.value);

/** What the page cannot continue with, by the order the user can fix it. */
const problem = computed<"client" | "redirect" | "organizations" | null>(() => {
  if (clientId === undefined) return "client";
  if (clientQuery.isPending.value) return null;
  if (clientQuery.error.value) {
    return isNotFound(clientQuery.error.value) ? "client" : null;
  }
  if (client.value === undefined) return null;
  if (!client.value.redirectUriRegistered) return "redirect";
  return client.value.organizations.length === 0 ? "organizations" : null;
});

const activeOrganizationId = computed(
  () => session.value?.session.activeOrganizationId ?? undefined,
);
const chosen = ref<string | undefined>(undefined);
const organizations = computed(() => client.value?.organizations ?? []);
/** The user's pick; until then the active organization, or the first one. */
const organizationId = computed({
  get: () =>
    chosen.value ??
    organizations.value.find((o) => o.id === activeOrganizationId.value)?.id ??
    organizations.value[0]?.id ??
    "",
  set: (value: string) => (chosen.value = value),
});
const organization = computed(() =>
  organizations.value.find((o) => o.id === organizationId.value),
);

/** The answer being sent, from the click until the browser leaves: the buttons wait and the answered one spins. */
const answering = ref<"approve" | "deny" | null>(null);
const submitting = computed(() => answering.value !== null);

/** Goes to `url` (the app, with a code or an error) and keeps the buttons off while the browser leaves. */
function leave(url: string): void {
  location.assign(url);
}

async function approve(): Promise<void> {
  const target = organization.value;
  if (target === undefined || submitting.value) return;
  answering.value = "approve";
  try {
    const organizationChanged = target.id !== activeOrganizationId.value;
    // Always: the consent binds to the active organization of the session, which another tab may have changed.
    const { error } = await setActiveOrganization({
      body: { organizationId: target.id },
    });
    if (error)
      throw new Error(
        errorMessage(error, "Could not choose the organization."),
      );
    leave(
      await approveConsent(location.search, {
        resume: organizationChanged || !isApprovalStep(location.search),
      }),
    );
  } catch (e) {
    answering.value = null;
    toast.error(errorMessage(e, "Could not connect the app."));
  }
}

async function deny(): Promise<void> {
  if (submitting.value) return;
  answering.value = "deny";
  try {
    leave(await denyConsent(location.search));
  } catch (e) {
    answering.value = null;
    toast.error(errorMessage(e, "Could not answer the app."));
  }
}

const PROBLEM_TEXT = {
  client: "This app is not known or was disabled.",
  redirect: "This app asked to return to an address it did not register.",
  organizations: "You are not a member of any organization yet.",
} as const;
</script>

<template>
  <div class="w-full max-w-md py-8" data-testid="oauth-consent-page">
    <div
      v-if="clientQuery.isPending.value && clientId !== undefined"
      class="flex flex-col gap-4 rounded-xl border border-border bg-card p-6"
      data-testid="oauth-consent-loading"
      aria-busy="true"
    >
      <div class="flex items-center gap-3">
        <Skeleton class="size-10 rounded-lg" />
        <div class="flex flex-col gap-2">
          <Skeleton class="h-3 w-30" />
          <Skeleton class="h-2.5 w-20" />
        </div>
      </div>
      <p class="text-sm text-muted-foreground">Checking the app…</p>
    </div>

    <div
      v-else-if="problem !== null || clientQuery.error.value"
      class="flex flex-col gap-2 rounded-xl border border-border bg-card p-6"
      data-testid="oauth-consent-error"
      role="alert"
    >
      <h1 class="text-lg font-semibold">
        {{
          problem === null
            ? errorMessage(
                clientQuery.error.value,
                "The app could not be checked.",
              )
            : PROBLEM_TEXT[problem]
        }}
      </h1>
      <p
        v-if="problem === 'organizations'"
        class="text-sm text-muted-foreground"
      >
        <RouterLink
          to="/onboarding"
          class="text-primary underline-offset-4 hover:underline"
          >Create an organization</RouterLink
        >, then connect the app again.
      </p>
      <p v-else class="text-sm text-muted-foreground">
        Close this window and connect again from the app.
      </p>
      <Button
        v-if="problem === null"
        class="mt-2 self-start"
        variant="outline"
        @click="clientQuery.refetch()"
        >Try again</Button
      >
    </div>

    <div
      v-else-if="client"
      class="flex flex-col gap-4 rounded-xl border border-border bg-card p-6"
    >
      <div class="flex items-center gap-3">
        <span
          class="flex size-10 shrink-0 items-center justify-center rounded-lg border border-border bg-muted text-muted-foreground"
          aria-hidden="true"
          ><AppWindow class="size-5"
        /></span>
        <div class="flex min-w-0 flex-col gap-1">
          <span
            class="truncate text-base font-semibold"
            data-testid="oauth-client-name"
            >{{ client.name }}</span
          >
          <span
            class="flex flex-wrap items-center gap-1.5 text-[13px] text-muted-foreground"
          >
            <template v-if="client.host !== null"
              >{{ client.host }} ·
            </template>
            <span data-testid="oauth-client-badge"
              ><OAuthOriginBadge
                :origin="client.origin"
                :redirects-bound="client.redirectsBound"
            /></span>
          </span>
        </div>
      </div>

      <Alert v-if="client.origin === 'dcr'" status="warning">
        <p class="col-start-2 text-[13px] text-warning">
          ctxflow cannot check who made this app. Approve it only if you started
          this connection.
        </p>
      </Alert>

      <Alert v-if="asksApi" status="warning" data-testid="oauth-api-warning">
        <p class="col-start-2 text-[13px] text-warning">
          Approve it only if you just ran
          <code class="font-mono">ctxflow login</code> on this computer.
        </p>
      </Alert>

      <h1 class="border-t border-border pt-4 text-lg font-semibold">
        {{ client.name }} wants to access ctxflow as you.
      </h1>

      <div class="flex flex-col gap-1.5">
        <Label for="oauth-org-select">Organization</Label>
        <Select v-model="organizationId" :disabled="submitting">
          <SelectTrigger
            id="oauth-org-select"
            class="w-full"
            data-testid="oauth-org-select"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem
              v-for="o in organizations"
              :key="o.id"
              :value="o.id"
              :data-testid="`oauth-org-option-${o.id}`"
              >{{ o.name }}</SelectItem
            >
          </SelectContent>
        </Select>
      </div>

      <div class="flex items-center justify-between text-sm">
        <span class="text-muted-foreground">Your role</span>
        <Badge variant="outline" data-testid="oauth-role">{{
          organization?.role
        }}</Badge>
      </div>

      <div>
        <p class="mb-1.5 text-sm font-medium">It will be able to:</p>
        <ul
          class="flex list-disc flex-col gap-1 pl-4.5 text-sm text-muted-foreground"
          data-testid="oauth-scope-list"
        >
          <template v-if="asksApi">
            <li>
              Read, create, change and delete data in
              {{ organization?.name }} with the API, as far as your role allows
            </li>
            <li>
              This includes API keys, data exports and the erasure of end users
            </li>
          </template>
          <li v-else>
            Read traces, metrics and data views of the projects you can see in
            {{ organization?.name }}
          </li>
          <li>Stay connected until you revoke it</li>
        </ul>
      </div>

      <div class="flex flex-col gap-1">
        <span class="text-[13px] text-muted-foreground"
          >After you approve, you go back to:</span
        >
        <code
          :class="[
            'break-all font-mono text-[13px]',
            (client.origin === 'dcr' || !client.redirectsBound) &&
              'font-semibold',
          ]"
          data-testid="oauth-redirect-host"
          >{{ redirectUri }}</code
        >
      </div>

      <div class="flex justify-end gap-2">
        <Button
          variant="outline"
          :disabled="submitting"
          data-testid="oauth-deny"
          @click="deny"
          ><Loader2Icon
            v-if="answering === 'deny'"
            class="animate-spin"
            aria-hidden="true"
          />Deny</Button
        >
        <Button
          :disabled="submitting || organization === undefined"
          data-testid="oauth-approve"
          @click="approve"
          ><Loader2Icon
            v-if="answering === 'approve'"
            class="animate-spin"
            aria-hidden="true"
          />Approve</Button
        >
      </div>
    </div>
  </div>
</template>
