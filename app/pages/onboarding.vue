<script setup lang="ts">
/** First run: create the first organization (or another one with `?new`). */
import { toast } from "vue-sonner";
import CtxflowLockup from "@/components/brand/CtxflowLockup.vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { errorMessage } from "@/lib/errors";
import { randomHex } from "@/lib/utils";
import { slugify } from "#shared/slug";

definePageMeta({ layout: "auth" });
useHead({ title: "Create organization · ctxflow" });

const route = useRoute();
const session = useSession();
const wantsNew = "new" in route.query;
if (!wantsNew && session.value?.session.activeOrganizationId != null) {
  await navigateTo("/projects");
}

const name = ref("");
const pending = ref(false);
const canSubmit = computed(() => slugify(name.value) !== "" && !pending.value);

async function submit(): Promise<void> {
  if (!canSubmit.value) return;
  pending.value = true;
  // The slug must be unique across organizations: add a short random suffix.
  const slug = `${slugify(name.value)}-${randomHex(4)}`;
  const { error } = await useAuthClient().organization.create({
    name: name.value.trim(),
    slug,
  });
  if (error) {
    pending.value = false;
    toast.error(errorMessage(error, "Could not create the organization."));
    return;
  }
  await loadSession();
  await refreshNuxtData();
  await navigateTo("/projects");
}
</script>

<template>
  <div
    data-testid="onboarding-form"
    class="w-full max-w-sm rounded-xl border border-border bg-card p-8 shadow-[0_18px_48px_rgba(0,0,0,.55)]"
  >
    <div class="mb-8 flex flex-col items-center gap-4">
      <CtxflowLockup :size="22" />
      <p class="text-center text-sm text-muted-foreground">
        Create your organization. Projects, members and keys live inside it.
      </p>
    </div>
    <form class="space-y-3" @submit.prevent="submit">
      <Label for="org-name" class="sr-only">Organization name</Label>
      <Input
        id="org-name"
        v-model="name"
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
    <p v-if="wantsNew" class="mt-6 text-center text-xs">
      <NuxtLink to="/projects" class="text-muted-foreground hover:underline"
        >Cancel</NuxtLink
      >
    </p>
  </div>
</template>
