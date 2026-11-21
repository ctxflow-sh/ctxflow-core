<script setup lang="ts">
/** Sign-in route. Auth backend is wired in M05 (ADR-004). */
import LoginForm from "@/components/auth/LoginForm.vue";

definePageMeta({ layout: "auth" });
useHead({ title: "Sign in · ctxflow" });

const route = useRoute();
const error = computed(() =>
  typeof route.query.error === "string" ? route.query.error : undefined,
);
const sent = computed(() => route.query.sent === "1");
</script>

<template>
  <LoginForm :error="error" :sent="sent" />
</template>
