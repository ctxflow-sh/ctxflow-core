<script setup lang="ts">
/** Screen of the email link `/license/activate#token=…`. It reads the token and activates. */
import { CircleAlert, CircleCheck, Loader } from "@lucide/vue";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import type { ActivationState } from "@/lib/license-view";

defineProps<{ state: ActivationState; plan?: string | null }>();

const emit = defineEmits<{ action: [] }>();

const ERRORS: Record<
  Exclude<ActivationState, "loading" | "success">,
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
              : 'text-destructive'
        "
      >
        <Loader v-if="state === 'loading'" class="size-5 animate-spin" />
        <CircleCheck v-else-if="state === 'success'" class="size-5" />
        <CircleAlert v-else class="size-5" />
      </span>
      <CardTitle>{{
        state === "loading"
          ? "Activating license"
          : state === "success"
            ? "License activated"
            : ERRORS[state].title
      }}</CardTitle>
      <CardDescription>{{
        state === "loading"
          ? "Contacting the license server."
          : state === "success"
            ? plan
              ? `Plan ${plan} is active on this instance.`
              : "This instance is licensed."
            : ERRORS[state].body
      }}</CardDescription>
    </CardHeader>
    <CardContent v-if="state === 'loading'">
      <div class="mx-auto h-1 w-40 overflow-hidden rounded-full bg-muted">
        <div class="h-full w-1/3 animate-pulse rounded-full bg-primary" />
      </div>
    </CardContent>
    <CardFooter v-else class="justify-center">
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
