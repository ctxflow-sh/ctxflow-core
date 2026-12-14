<script setup lang="ts">
/**
 * How an OAuth app registered, as a badge: verified by the domain of its `client_id` (CIMD),
 * registered by the administrator (CLI), or unverified (it registered itself).
 */
import { Badge } from "@/components/ui/badge";
import type { OAuthClientOrigin } from "#shared/oauth";

defineProps<{ origin: OAuthClientOrigin }>();

const LABELS: Record<OAuthClientOrigin, string> = {
  cimd: "Verified by domain",
  cli: "Registered by your administrator",
  dcr: "Unverified app",
};
const TONES: Record<OAuthClientOrigin, string> = {
  cimd: "border-success/40 bg-success/10 text-success",
  cli: "",
  dcr: "border-warning/40 bg-warning/10 text-warning",
};
</script>

<template>
  <Badge variant="outline" :class="TONES[origin]">{{ LABELS[origin] }}</Badge>
</template>
