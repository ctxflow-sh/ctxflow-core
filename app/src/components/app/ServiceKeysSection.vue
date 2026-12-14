<script setup lang="ts">
/**
 * Service keys of the organization (CI and automation): the list, Create (name, role up to the
 * caller's own, optional project and expiry), the secret shown once, and Revoke. A viewer sees the
 * keys; Create and Revoke are shown disabled with the reason.
 */
import { Plus } from "@lucide/vue";
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { computed, ref } from "vue";
import CredentialDialogs from "@/components/app/CredentialDialogs.vue";
import CredentialRows from "@/components/app/CredentialRows.vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { useCredentialFlow } from "@/composables/useCredentialFlow";
import { useOrgRole } from "@/composables/useOrgRole";
import { orpc } from "@/lib/orpc";
import { ORG_ROLES, ROLE_DESCRIPTIONS } from "#shared/access";
import {
  SERVICE_KEY_MAX_DAYS_LIMIT,
  SERVICE_KEY_ROLES,
  type ServiceKeyRole,
} from "#shared/credentials";

/** Value of the project select that means no project: the key reaches the whole organization. */
const WHOLE_ORGANIZATION = "all";
const NOTE_ID = "service-keys-note";
/** Expiry the create dialog starts with: within the default maximum of 90 days. */
const DEFAULT_EXPIRY_DAYS = 30;

const { can, role: myRole } = useOrgRole();
const queryClient = useQueryClient();

const keysQuery = useQuery(orpc.credentials.serviceKeys.list.queryOptions());
const projectsQuery = useQuery(orpc.projects.list.queryOptions());
const projectName = computed(
  () => new Map((projectsQuery.data.value ?? []).map((p) => [p.id, p.name])),
);

const canCreate = computed(() => can({ apiKey: ["create"] }));
const canRevoke = computed(() => can({ apiKey: ["revoke"] }));

/** A role is open when it is not above the caller's own (`ORG_ROLES` runs from the highest down). */
function roleAllowed(role: ServiceKeyRole): boolean {
  return (
    myRole.value !== null &&
    ORG_ROLES.indexOf(role) >= ORG_ROLES.indexOf(myRole.value)
  );
}

const name = ref("");
const role = ref<ServiceKeyRole>("viewer");
const project = ref(WHOLE_ORGANIZATION);
/** The number input gives a number once typed in, a string when empty. */
const expiry = ref<string | number>(DEFAULT_EXPIRY_DAYS);

/** Days typed in the form: undefined when empty (the server applies the instance maximum), null when not a whole number in range. */
const expiryDays = computed<number | null | undefined>(() => {
  const text = String(expiry.value).trim();
  if (text === "") return undefined;
  const days = Number(text);
  return Number.isInteger(days) &&
    days >= 1 &&
    days <= SERVICE_KEY_MAX_DAYS_LIMIT
    ? days
    : null;
});

const createKey = useMutation(
  orpc.credentials.serviceKeys.create.mutationOptions(),
);
const revokeKey = useMutation(
  orpc.credentials.serviceKeys.revoke.mutationOptions(),
);

function openCreate(): void {
  name.value = "";
  role.value = "viewer";
  project.value = WHOLE_ORGANIZATION;
  expiry.value = DEFAULT_EXPIRY_DAYS;
  createOpen.value = true;
}

async function reload(): Promise<void> {
  await queryClient.invalidateQueries({
    queryKey: orpc.credentials.serviceKeys.list.key(),
  });
}

const { createOpen, pending, secret, revokeTarget, create, revoke } =
  useCredentialFlow("service key", reload);

function createKeyConfirmed(): Promise<boolean> | undefined {
  if (name.value.trim() === "" || expiryDays.value === null) return;
  return create(() =>
    createKey.mutateAsync({
      name: name.value,
      role: role.value,
      projectId:
        project.value === WHOLE_ORGANIZATION ? undefined : project.value,
      expiresInDays: expiryDays.value ?? undefined,
    }),
  );
}

function revokeConfirmed(): Promise<void> {
  return revoke((target) => revokeKey.mutateAsync({ keyId: target.id }));
}

function scopeOf(row: { projectId?: string | null }): string | null {
  if (row.projectId === undefined) return null;
  if (row.projectId === null) return "Whole organization";
  const found = projectName.value.get(row.projectId);
  return found === undefined ? "One project" : `Project: ${found}`;
}
</script>

<template>
  <section class="flex flex-col gap-3" data-testid="service-keys">
    <div class="flex flex-wrap items-end justify-between gap-3">
      <div class="flex flex-col gap-0.5">
        <h2 class="text-lg font-semibold tracking-[-0.01em]">Service keys</h2>
        <p class="text-sm text-muted-foreground">
          {{
            canCreate || myRole === null
              ? "Owned by the organization. For CI and automation."
              : "You can see the keys. Members and admins create and revoke them."
          }}
        </p>
      </div>
      <Button
        :disabled="!canCreate || pending"
        :aria-describedby="canCreate ? undefined : NOTE_ID"
        data-testid="service-key-create"
        @click="openCreate"
        ><Plus />Create service key</Button
      >
    </div>

    <CredentialRows
      :pending="keysQuery.isPending.value"
      :error="keysQuery.error.value"
      :rows="keysQuery.data.value ?? []"
      testid="service-key"
      empty-text="No service keys yet."
      :can-revoke="canRevoke"
      :revoke-note-id="NOTE_ID"
      :scope-of="(row) => ('role' in row ? scopeOf(row) : null)"
      @revoke="(row) => (revokeTarget = row)"
      @retry="keysQuery.refetch()"
    />

    <p
      v-if="!canCreate && myRole !== null"
      :id="NOTE_ID"
      class="text-[13px] text-muted-foreground"
      data-testid="service-keys-note"
    >
      Your role is {{ myRole }}. Ask a member or an admin of the organization to
      create or revoke a service key.
    </p>

    <CredentialDialogs
      v-model:create-open="createOpen"
      :pending="pending"
      create-title="Create service key"
      create-description="The key belongs to the organization, not to you. It works after you leave."
      :create-disabled="name.trim() === '' || expiryDays === null"
      cancelable
      create-testid="service-key-create-submit"
      :secret="secret"
      secret-title="Copy your service key"
      secret-copy-label="Copy the service key"
      secret-done-testid="credential-done"
      secret-testid="credential-secret"
      secret-copy-testid="credential-secret-copy"
      :revoke-name="revokeTarget?.name ?? null"
      revoke-description="Anything that uses this key stops working at once. This cannot be undone."
      revoke-testid="credential-revoke-confirm"
      @create="createKeyConfirmed"
      @done="secret = null"
      @revoke="revokeConfirmed"
      @cancel-revoke="revokeTarget = null"
    >
      <template #fields>
        <div class="flex flex-col gap-1.75">
          <Label for="service-key-create-name">Name</Label>
          <Input
            id="service-key-create-name"
            v-model="name"
            placeholder="ci-deploy"
            maxlength="80"
            data-testid="service-key-create-name"
            :disabled="pending"
          />
        </div>
        <div class="flex flex-col gap-1.75">
          <Label for="service-key-create-role">Role</Label>
          <Select v-model="role" :disabled="pending">
            <SelectTrigger
              id="service-key-create-role"
              class="w-full"
              data-testid="service-key-create-role"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent class="max-w-80">
              <SelectItem
                v-for="r in SERVICE_KEY_ROLES"
                :key="r"
                :value="r"
                :disabled="!roleAllowed(r)"
                :description="
                  roleAllowed(r)
                    ? ROLE_DESCRIPTIONS[r]
                    : 'You cannot give a role above yours.'
                "
                :data-testid="`service-key-create-role-option-${r}`"
                >{{ r }}</SelectItem
              >
            </SelectContent>
          </Select>
        </div>
        <div class="flex flex-col gap-1.75">
          <Label for="service-key-create-project">Project (optional)</Label>
          <Select v-model="project" :disabled="pending">
            <SelectTrigger
              id="service-key-create-project"
              class="w-full"
              data-testid="service-key-create-project"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem
                :value="WHOLE_ORGANIZATION"
                :data-testid="`service-key-create-project-option-${WHOLE_ORGANIZATION}`"
                >Whole organization</SelectItem
              >
              <SelectItem
                v-for="p in projectsQuery.data.value ?? []"
                :key="p.id"
                :value="p.id"
                >{{ p.name }}</SelectItem
              >
            </SelectContent>
          </Select>
        </div>
        <div class="flex flex-col gap-1.75">
          <Label for="service-key-create-expiry">Expires in (days)</Label>
          <Input
            id="service-key-create-expiry"
            v-model="expiry"
            type="number"
            min="1"
            :max="SERVICE_KEY_MAX_DAYS_LIMIT"
            placeholder="Instance maximum"
            aria-describedby="service-key-create-expiry-hint"
            :aria-invalid="expiryDays === null"
            data-testid="service-key-create-expiry"
            :disabled="pending"
          />
          <p
            id="service-key-create-expiry-hint"
            class="text-[13px] text-muted-foreground"
          >
            A key always expires. Empty uses the instance maximum (90 days by
            default).
          </p>
        </div>
      </template>
    </CredentialDialogs>
  </section>
</template>
