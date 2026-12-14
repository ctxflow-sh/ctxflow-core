<script setup lang="ts">
/**
 * Personal access tokens of the signed-in user (scripts): the list, Create (name and expiry of 1 to
 * 365 days), the secret shown once, and Revoke. A token is fixed to the active organization and
 * acts with the user's role there.
 */
import { computed, ref } from "vue";
import { Plus } from "@lucide/vue";
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { useCredentialFlow } from "@/composables/useCredentialFlow";
import { useFullOrganization } from "@/composables/useFullOrganization";
import { useSession } from "@/composables/useSession";
import CredentialDialogs from "@/components/app/CredentialDialogs.vue";
import CredentialRows from "@/components/app/CredentialRows.vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { orpc } from "@/lib/orpc";
import { PERSONAL_TOKEN_MAX_DAYS } from "#shared/credentials";

const DEFAULT_DAYS = "30";

const queryClient = useQueryClient();
const session = useSession();
const organization = useFullOrganization();
const organizationName = computed(
  () => organization.data.value?.name ?? "this organization",
);

const tokensQuery = useQuery(
  orpc.credentials.personalTokens.list.queryOptions(),
);

const name = ref("");
/** The number input gives a number once typed in, a string when empty. */
const expiry = ref<string | number>(DEFAULT_DAYS);

/** Days typed in the form; null when not a whole number from 1 to the longest life. */
const expiryDays = computed<number | null>(() => {
  const text = String(expiry.value).trim();
  const days = text === "" ? Number.NaN : Number(text);
  return Number.isInteger(days) && days >= 1 && days <= PERSONAL_TOKEN_MAX_DAYS
    ? days
    : null;
});

const createToken = useMutation(
  orpc.credentials.personalTokens.create.mutationOptions(),
);
const revokeToken = useMutation(
  orpc.credentials.personalTokens.revoke.mutationOptions(),
);

function openCreate(): void {
  name.value = "";
  expiry.value = DEFAULT_DAYS;
  createOpen.value = true;
}

async function reload(): Promise<void> {
  await queryClient.invalidateQueries({
    queryKey: orpc.credentials.personalTokens.list.key(),
  });
}

const { createOpen, pending, secret, revokeTarget, create, revoke } =
  useCredentialFlow("personal access token", reload);

function createTokenConfirmed(): Promise<boolean> | undefined {
  const days = expiryDays.value;
  if (name.value.trim() === "" || days === null) return;
  return create(() =>
    createToken.mutateAsync({ name: name.value, expiresInDays: days }),
  );
}

function revokeConfirmed(): Promise<void> {
  return revoke((target) => revokeToken.mutateAsync({ keyId: target.id }));
}

/** The list holds the tokens of every organization of the user: the ones of another are marked. */
function scopeOf(row: { organizationId?: string }): string | null {
  if (row.organizationId === undefined) return null;
  return row.organizationId === session.value?.session.activeOrganizationId
    ? null
    : "Another organization";
}
</script>

<template>
  <section class="flex flex-col gap-3" data-testid="personal-tokens">
    <div class="flex flex-wrap items-end justify-between gap-3">
      <div class="flex flex-col gap-0.5">
        <h2 class="text-lg font-semibold tracking-[-0.01em]">
          Personal access tokens
        </h2>
        <p class="text-sm text-muted-foreground">
          Yours only. A token acts with your role in {{ organizationName }}. It
          expires in 1 to 365 days.
        </p>
      </div>
      <Button
        :disabled="pending"
        data-testid="personal-token-create"
        @click="openCreate"
        ><Plus />Create token</Button
      >
    </div>

    <CredentialRows
      :pending="tokensQuery.isPending.value"
      :error="tokensQuery.error.value"
      :rows="tokensQuery.data.value ?? []"
      testid="personal-token"
      empty-text="No personal access tokens yet."
      :can-revoke="true"
      :scope-of="(row) => ('organizationId' in row ? scopeOf(row) : null)"
      @revoke="(row) => (revokeTarget = row)"
      @retry="tokensQuery.refetch()"
    />

    <CredentialDialogs
      v-model:create-open="createOpen"
      :pending="pending"
      create-title="Create personal access token"
      :create-description="`Acts as you, with your role in ${organizationName}.`"
      :create-disabled="name.trim() === '' || expiryDays === null"
      cancelable
      create-testid="personal-token-create-submit"
      :secret="secret"
      secret-title="Copy your personal access token"
      secret-copy-label="Copy the personal access token"
      secret-done-testid="credential-done"
      :revoke-name="revokeTarget?.name ?? null"
      revoke-description="Scripts that use this token stop working at once. This cannot be undone."
      revoke-testid="credential-revoke-confirm"
      @create="createTokenConfirmed"
      @done="secret = null"
      @revoke="revokeConfirmed"
      @cancel-revoke="revokeTarget = null"
    >
      <template #fields>
        <div class="flex flex-col gap-1.75">
          <Label for="personal-token-create-name">Name</Label>
          <Input
            id="personal-token-create-name"
            v-model="name"
            placeholder="laptop-script"
            maxlength="80"
            data-testid="personal-token-create-name"
            :disabled="pending"
          />
        </div>
        <div class="flex flex-col gap-1.75">
          <Label for="personal-token-create-expiry">Expires in (days)</Label>
          <Input
            id="personal-token-create-expiry"
            v-model="expiry"
            type="number"
            min="1"
            :max="PERSONAL_TOKEN_MAX_DAYS"
            aria-describedby="personal-token-create-expiry-hint"
            :aria-invalid="expiryDays === null"
            data-testid="personal-token-create-expiry"
            :disabled="pending"
          />
          <p
            id="personal-token-create-expiry-hint"
            class="text-[13px] text-muted-foreground"
          >
            1 to 365 days.
          </p>
        </div>
      </template>
    </CredentialDialogs>
  </section>
</template>
