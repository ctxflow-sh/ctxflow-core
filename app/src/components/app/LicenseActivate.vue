<script setup lang="ts">
/**
 * Screen of the email link `/license/activate#token=…`. It first asks the admin to confirm (an
 * activation can replace the license of the instance), then shows the outcome.
 */
import { CircleAlert, CircleCheck, Loader, TriangleAlert } from "@lucide/vue";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { STATE_LABEL, formatEpochDay } from "@/lib/license-view";
import type { ActivationState } from "@/lib/license-view";
import type { LicenseState } from "#shared/license";

/** The license the instance holds now, which a confirmed activation replaces. */
export interface CurrentLicense {
  state: LicenseState;
  plan: string | null;
  exp: number | null;
}

defineProps<{
  state: ActivationState;
  plan?: string | null;
  current?: CurrentLicense | null;
}>();

const emit = defineEmits<{ action: []; confirm: []; cancel: [] }>();

const ERRORS: Record<
  Exclude<ActivationState, "loading" | "confirm" | "success">,
  { title: string; body: string; action: string }
> = {
  invalid: {
    title: "This link is not valid",
    body: "The token was not accepted. Use the latest email, or enter the key by hand.",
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
  network: {
    title: "Cannot reach the license server",
    body: "Check the connection of this instance. For air-gapped setups, paste a certificate instead.",
    action: "Try again",
  },
};
</script>

<template>
  <Card
    class="w-full max-w-md text-center"
    :data-testid="`activate-${state}`"
    role="status"
  >
    <CardHeader class="justify-items-center">
      <span
        class="mb-1 flex size-11 items-center justify-center rounded-full border border-border"
        :class="
          state === 'success'
            ? 'text-success'
            : state === 'loading'
              ? 'text-muted-foreground'
              : state === 'confirm'
                ? 'text-warning'
                : 'text-destructive'
        "
      >
        <Loader v-if="state === 'loading'" class="size-5 animate-spin" />
        <TriangleAlert v-else-if="state === 'confirm'" class="size-5" />
        <CircleCheck v-else-if="state === 'success'" class="size-5" />
        <CircleAlert v-else class="size-5" />
      </span>
      <CardTitle>{{
        state === "loading"
          ? "Activating license"
          : state === "confirm"
            ? "Activate this license?"
            : state === "success"
              ? "License activated"
              : ERRORS[state].title
      }}</CardTitle>
      <CardDescription>{{
        state === "loading"
          ? "Contacting the license server."
          : state === "confirm"
            ? "A link asked to activate a license on this instance. Activate it only if you expect it and trust where the link came from."
            : state === "success"
              ? plan
                ? `Plan ${plan} is active on this instance.`
                : "This instance is licensed."
              : ERRORS[state].body
      }}</CardDescription>
    </CardHeader>
    <CardContent v-if="state === 'confirm'" class="flex flex-col gap-3 text-sm">
      <p
        v-if="current && current.state !== 'unlicensed'"
        class="rounded-md border border-warning p-3 text-left"
        data-testid="activate-replaces"
      >
        This instance already has a license: plan
        <strong data-testid="activate-current-plan">{{
          current.plan ?? "unknown"
        }}</strong>
        ({{ STATE_LABEL[current.state].toLowerCase()
        }}<template v-if="current.exp !== null"
          >, expires {{ formatEpochDay(current.exp) }}</template
        >). Activating replaces it.
      </p>
      <p v-else class="text-muted-foreground" data-testid="activate-no-current">
        This instance has no license yet.
      </p>
    </CardContent>
    <CardFooter v-if="state === 'confirm'" class="justify-center gap-2">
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
    </CardFooter>
    <CardContent v-else-if="state === 'loading'">
      <div class="mx-auto h-1 w-40 overflow-hidden rounded-full bg-muted">
        <div class="h-full w-1/3 animate-pulse rounded-full bg-primary" />
      </div>
    </CardContent>
    <CardFooter
      v-if="state !== 'loading' && state !== 'confirm'"
      class="justify-center"
    >
      <Button
        :variant="state === 'success' ? 'default' : 'outline'"
        data-testid="activate-action"
        @click="emit('action')"
      >
        {{ state === "success" ? "Go to license" : ERRORS[state].action }}
      </Button>
    </CardFooter>
  </Card>
</template>
