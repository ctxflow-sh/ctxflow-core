<script setup lang="ts">
/** Sign-in route: magic link and Google through Better Auth (ADR-004). */
import LoginForm from "@/components/auth/LoginForm.vue";

definePageMeta({ layout: "auth" });
useHead({ title: "Sign in · ctxflow" });

const route = useRoute();
const authClient = useAuthClient();
const { data: providers } = await useFetch("/api/auth-providers");

const pending = ref(false);
const sent = ref(false);
const failure = ref<string | undefined>(undefined);
// Errors from the OAuth / magic-link callbacks come back as ?error=<code>.
const error = computed(
  () =>
    failure.value ??
    (typeof route.query.error === "string" ? route.query.error : undefined),
);

/** Runs an auth request, mapping a failed result to an error code. */
async function run(
  request: () => Promise<{ error: { status: number } | null }>,
  fallback: string,
): Promise<boolean> {
  pending.value = true;
  failure.value = undefined;
  try {
    const result = await request();
    if (result.error === null) return true;
    failure.value = result.error.status === 429 ? "rate_limited" : fallback;
  } catch {
    failure.value = fallback;
  } finally {
    pending.value = false;
  }
  return false;
}

async function onMagicLink(email: string): Promise<void> {
  sent.value = await run(
    () => authClient.signIn.magicLink({ email, callbackURL: "/" }),
    "email_failed",
  );
}

async function onGoogle(): Promise<void> {
  await run(
    () =>
      authClient.signIn.social({
        provider: "google",
        callbackURL: "/",
        errorCallbackURL: "/login",
      }),
    "failed",
  );
}
</script>

<template>
  <LoginForm
    :error="error"
    :sent="sent"
    :pending="pending"
    :google-enabled="providers?.google ?? false"
    @magic-link="onMagicLink"
    @google="onGoogle"
  />
</template>
