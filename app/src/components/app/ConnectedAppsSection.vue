<script setup lang="ts">
/**
 * Apps the signed-in user approved to use ctxflow as them (OAuth consents): the list with how each
 * registered, the organization and the day of the approval, and Revoke with a confirmation. A
 * revoked app is disconnected at once. Only the user's own consents are listed.
 */
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { ref } from "vue";
import { useClientNow } from "@/composables/useClientNow";
import { formatAgo } from "@/lib/api-keys";
import { toast } from "vue-sonner";
import OAuthOriginBadge from "@/components/app/OAuthOriginBadge.vue";
import DescribedPanel from "@/components/app/DescribedPanel.vue";
import QueryState from "@/components/app/QueryState.vue";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import { errorMessage } from "@/lib/errors";
import { formatDay } from "@/lib/format";
import { TONE_TEXT } from "@/lib/state-tone";
import {
  listOAuthConsentsOptions,
  revokeOAuthConsentMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import { operationKey } from "@/lib/api-client";

const queryClient = useQueryClient();
const now = useClientNow();
const appsQuery = useQuery(listOAuthConsentsOptions());
const revokeApp = useMutation(revokeOAuthConsentMutation());

/** Green dot and text while the last use is within the last day; an outline dot (and plain text) when older or never. */
function recentlyUsed(lastUsedAt: string | null): boolean {
  return (
    lastUsedAt !== null &&
    now.value !== null &&
    now.value - Date.parse(lastUsedAt) < 24 * 60 * 60 * 1000
  );
}

/** The app the user is about to revoke; null while the confirmation is closed. */
const target = ref<{ id: string; name: string } | null>(null);

async function revoke(): Promise<void> {
  const app = target.value;
  if (app === null || revokeApp.isPending.value) return;
  try {
    await revokeApp.mutateAsync({ path: { consentId: app.id } });
    target.value = null;
    await queryClient.invalidateQueries({
      queryKey: operationKey("listOAuthConsents"),
    });
  } catch (e) {
    toast.error(errorMessage(e, "Could not revoke the app."));
  }
}
</script>

<template>
  <DescribedPanel
    title="Connected apps"
    :border="['r', 'b']"
    data-testid="connected-apps"
  >
    <template #description>
      Apps you approved to use ctxflow as you. Revoke one to disconnect it at
      once.
    </template>

    <QueryState
      :pending="appsQuery.isPending.value"
      :error="appsQuery.error.value"
      @retry="appsQuery.refetch()"
    >
      <template #loading>
        <div
          class="flex flex-col gap-2 px-3.5 py-3"
          data-testid="oauth-apps-loading"
          aria-busy="true"
        >
          <span class="sr-only">Loading…</span>
          <Skeleton v-for="n in 2" :key="n" class="h-14 w-full" />
        </div>
      </template>
      <ul class="divide-y divide-border" data-testid="oauth-apps-rows">
        <li
          v-if="(appsQuery.data.value ?? []).length === 0"
          class="px-3.5 py-3 text-sm text-muted-foreground"
          data-testid="oauth-apps-empty"
        >
          No connected apps yet.
        </li>
        <li
          v-for="app in appsQuery.data.value ?? []"
          :key="app.id"
          class="grid grid-cols-[0.75rem_minmax(0,1fr)_auto] items-center gap-x-3 px-3.5 py-2"
          :data-testid="`oauth-app-row-${app.id}`"
        >
          <span
            :class="[
              'size-2 rounded-full',
              recentlyUsed(app.lastUsedAt)
                ? 'bg-success'
                : 'border-2 border-muted-foreground/60',
            ]"
            aria-hidden="true"
          />
          <div class="flex min-w-0 flex-col gap-0.5">
            <div class="flex flex-wrap items-center gap-x-2 gap-y-0.5">
              <span
                class="truncate text-sm font-medium"
                :data-testid="`oauth-app-name-${app.id}`"
                >{{ app.clientName }}</span
              >
              <OAuthOriginBadge
                :origin="app.origin"
                :redirects-bound="app.redirectsBound"
              />
            </div>
            <p class="text-[13px] text-muted-foreground">
              <template v-if="app.organizationName !== null"
                >{{ app.organizationName }} · </template
              >approved {{ formatDay(app.approvedAt) }} ·
              <span
                :class="recentlyUsed(app.lastUsedAt) ? TONE_TEXT.ok : ''"
                :data-testid="`oauth-app-state-${app.id}`"
                >{{
                  app.lastUsedAt === null
                    ? "never used"
                    : `last used · ${
                        now === null
                          ? formatDay(app.lastUsedAt)
                          : formatAgo(app.lastUsedAt, now)
                      }`
                }}</span
              >
            </p>
          </div>
          <Button
            variant="outline"
            size="sm"
            class="border-destructive/50 text-destructive"
            :data-testid="`oauth-app-revoke-${app.id}`"
            @click="target = { id: app.id, name: app.clientName }"
            >Revoke</Button
          >
        </li>
      </ul>
    </QueryState>

    <Dialog
      :open="target !== null"
      @update:open="(open) => !open && (target = null)"
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Revoke "{{ target?.name }}"?</DialogTitle>
          <DialogDescription>
            The app stops working at once and has to ask for your approval
            again. This cannot be undone.
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" @click="target = null">Cancel</Button>
          <Button
            variant="destructive"
            data-testid="oauth-app-revoke-confirm"
            :disabled="revokeApp.isPending.value"
            @click="revoke"
          >
            Revoke
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </DescribedPanel>
</template>
