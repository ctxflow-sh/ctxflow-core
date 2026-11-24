<script setup lang="ts">
/** Notice of an adapters state: no signing key (503), role without edit rights, stale draft (409). */
import { CircleAlert, KeyRound, LockKeyhole } from "@lucide/vue";
import { Alert } from "@/components/ui/alert";

defineProps<{
  kind: "no-key" | "denied" | "conflict" | "schema";
  /** Role of the user, named in the `denied` text. */
  role?: string;
}>();
</script>

<template>
  <Alert v-if="kind === 'no-key'" status="warning" data-testid="state-no-key">
    <div data-slot="alert-description" class="text-[13px]">
      <p class="flex items-center gap-1.5 font-medium">
        <KeyRound class="size-3.5" aria-hidden="true" /> This deployment cannot
        sign adapters
      </p>
      <p class="mt-1 text-muted-foreground">
        The control plane has no signing key, so a publish is refused (503).
        Your draft is safe. Ask the operator of this deployment to set
        <code class="font-mono text-foreground"
          >CTXFLOW_ADAPTER_SIGNING_KEY</code
        >
        (a PKCS#8 PEM, or the base64 of the 32-byte seed) and restart, then
        publish again. Reading and saving drafts keep working.
      </p>
    </div>
  </Alert>
  <Alert
    v-else-if="kind === 'schema'"
    status="warning"
    data-testid="state-schema"
  >
    <div data-slot="alert-description" class="text-[13px]">
      <p class="flex items-center gap-1.5 font-medium">
        <KeyRound class="size-3.5" aria-hidden="true" /> The adapter schema
        cannot be used (503)
      </p>
      <p class="mt-1 text-muted-foreground">
        This is a deployment error, not a problem of your document. Your draft
        is safe: ask the operator of this deployment to check the server log.
      </p>
    </div>
  </Alert>
  <Alert
    v-else-if="kind === 'denied'"
    status="destructive"
    data-testid="state-denied"
  >
    <div data-slot="alert-description" class="text-[13px]">
      <p class="flex items-center gap-1.5 font-medium">
        <LockKeyhole class="size-3.5" aria-hidden="true" /> Only owners and
        admins manage adapters
      </p>
      <p class="mt-1 text-muted-foreground">
        Your role in this organization is
        <strong class="text-foreground">{{ role ?? "member" }}</strong>. You can
        see the adapters and their versions. Ask an owner or admin to create,
        edit or publish.
      </p>
    </div>
  </Alert>
  <Alert v-else status="warning" data-testid="state-conflict">
    <div data-slot="alert-description" class="text-[13px]">
      <p class="flex items-center gap-1.5 font-medium">
        <CircleAlert class="size-3.5" aria-hidden="true" /> The draft changed
        while you were reviewing (409)
      </p>
      <p class="mt-1 text-muted-foreground">
        Someone saved a new draft, or this exact version is already published.
        Nothing was published. Reload the draft to see what is open now.
      </p>
      <slot />
    </div>
  </Alert>
</template>
