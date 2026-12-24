<script setup lang="ts">
/**
 * Screen of the email link `/license/activate#token=…`. It first asks the admin to confirm (an
 * activation can replace the license of the instance), then shows the outcome.
 */
import { CircleAlert, CircleCheck, Loader, TriangleAlert } from "@lucide/vue";
import { Button } from "@/components/ui/button";
import Panel from "@/components/views/Panel.vue";
import { STATE_LABEL, formatEpochDay } from "@/lib/license-view";
import type { ActivationState, CurrentLicense } from "@/lib/license-view";

defineProps<{
  state: ActivationState;
  plan?: string | null;
  current?: CurrentLicense | null;
  /** Account page of the ctxflow hub, where a new activation link is made. */
  accountUrl?: string | null;
}>();

const emit = defineEmits<{ action: []; confirm: []; cancel: [] }>();

/** A link that no longer works: the way on is a new one, made on the hub. */
const NEW_LINK =
  "The link was already used, has expired or is incomplete. Create a new activation link on the license page of the ctxflow hub.";

const ERRORS: Record<
  Exclude<ActivationState, "loading" | "confirm" | "success">,
  { title: string; body: string; action: string }
> = {
  invalid: {
    title: "This link is not valid",
    body: NEW_LINK,
    action: "Open license page",
  },
  full: {
    title: "No instances left",
    body: "This license is already active on its maximum number of instances. Free one, then try again.",
    action: "Try again",
  },
  cancelled: {
    title: "License cancelled",
    body: "This license was cancelled and cannot be activated.",
    action: "Open license page",
  },
  forbidden: {
    title: "Not allowed",
    body: "Only an instance administrator can activate a license. Sign in with an administrator account, then open the link again.",
    action: "Open license page",
  },
  "no-token": {
    title: "Nothing to activate",
    body: NEW_LINK,
    action: "Open license page",
  },
  network: {
    title: "Cannot reach the ctxflow hub",
    body: "Check CTXFLOW_HUB_URL and the outbound network of the server. For air-gapped setups, paste a certificate instead.",
    action: "Try again",
  },
  busy: {
    title: "Another request is in progress",
    body: "Try again in a moment.",
    action: "Try again",
  },
  failed: {
    title: "Activation failed",
    body: "Something went wrong. Try again.",
    action: "Try again",
  },
};
</script>

<template>
  <Panel
    :border="['t', 'r', 'b', 'l']"
    class="w-full max-w-md py-6 text-center"
    :data-testid="`activate-${state}`"
    role="status"
  >
    <div class="flex flex-col items-center gap-1.5 px-6">
      <span
        class="mb-1 flex size-11 items-center justify-center rounded-full border border-border"
        :class="
          state === 'success'
            ? 'text-success'
            : state === 'loading'
              ? 'text-muted-foreground'
              : state === 'confirm'
                ? 'text-warning'
                : state === 'no-token'
                  ? 'text-muted-foreground'
                  : 'text-destructive'
        "
      >
        <Loader v-if="state === 'loading'" class="size-5 animate-spin" />
        <TriangleAlert v-else-if="state === 'confirm'" class="size-5" />
        <CircleCheck v-else-if="state === 'success'" class="size-5" />
        <CircleAlert v-else class="size-5" />
      </span>
      <h2 class="text-base font-semibold">
        {{
          state === "loading"
            ? "Activating license"
            : state === "confirm"
              ? "Activate this license?"
              : state === "success"
                ? "License activated"
                : ERRORS[state].title
        }}
      </h2>
      <p class="text-sm text-muted-foreground">
        {{
          state === "loading"
            ? "Contacting the ctxflow hub."
            : state === "confirm"
              ? "A link asked to activate a license on this instance. Activate it only if you expect it and trust where the link came from."
              : state === "success"
                ? plan
                  ? `Plan ${plan} is active on this instance.`
                  : "This instance is licensed."
                : ERRORS[state].body
        }}
      </p>
      <a
        v-if="accountUrl && (state === 'invalid' || state === 'no-token')"
        :href="accountUrl"
        target="_blank"
        rel="noopener noreferrer"
        class="text-sm text-primary underline-offset-4 hover:underline"
        data-testid="activate-hub"
        >Open the ctxflow hub</a
      >
    </div>
    <div
      v-if="state === 'confirm' || (state === 'no-token' && current)"
      class="flex flex-col gap-3 px-6 pt-4 text-sm"
    >
      <p
        v-if="current && current.state !== 'unlicensed'"
        class="rounded-md border p-3 text-left"
        :class="state === 'confirm' ? 'border-warning' : 'border-border'"
        :data-testid="
          state === 'confirm' ? 'activate-replaces' : 'activate-current'
        "
      >
        {{
          state === "confirm"
            ? "This instance already has a license: plan"
            : "Current license: plan"
        }}
        <strong data-testid="activate-current-plan">{{
          current.plan ?? "unknown"
        }}</strong>
        ({{ STATE_LABEL[current.state].toLowerCase()
        }}<template v-if="current.exp !== null"
          >, expires {{ formatEpochDay(current.exp) }}</template
        >).<template v-if="state === 'confirm'">
          Activating replaces it.</template
        >
      </p>
      <p v-else class="text-muted-foreground" data-testid="activate-no-current">
        This instance has no license yet.
      </p>
    </div>
    <div v-if="state === 'confirm'" class="flex justify-center gap-2 px-6 pt-4">
      <Button
        variant="outline"
        data-testid="activate-dismiss"
        @click="emit('cancel')"
      >
        Cancel
      </Button>
      <Button data-testid="activate-submit" @click="emit('confirm')">
        Activate
      </Button>
    </div>
    <div v-else-if="state === 'loading'" class="px-6 pt-4">
      <div class="mx-auto h-1 w-40 overflow-hidden rounded-full bg-muted">
        <div class="h-full w-1/3 animate-pulse rounded-full bg-primary" />
      </div>
    </div>
    <div
      v-if="state !== 'loading' && state !== 'confirm'"
      class="flex justify-center px-6 pt-4"
    >
      <Button
        :variant="state === 'success' ? 'default' : 'outline'"
        data-testid="activate-action"
        @click="emit('action')"
      >
        {{ state === "success" ? "Go to license" : ERRORS[state].action }}
      </Button>
    </div>
  </Panel>
</template>
