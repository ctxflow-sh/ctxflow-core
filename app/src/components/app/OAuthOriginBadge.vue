<script setup lang="ts">
/**
 * How an OAuth app registered, as a badge: verified by the domain of its `client_id` (CIMD),
 * registered by the administrator (CLI), unverified (it registered itself), or built into ctxflow. A CIMD app whose
 * redirect addresses are not on the origin of its `client_id` is not verified: the domain does not
 * vouch for where the code goes.
 */
import { computed } from "vue";
import { Badge } from "@/components/ui/badge";
import type { OAuthClientOrigin } from "#shared/oauth";

const props = defineProps<{
  origin: OAuthClientOrigin;
  redirectsBound: boolean;
}>();

const LABELS: Record<OAuthClientOrigin, string> = {
  cimd: "Verified by domain",
  cli: "Registered by your administrator",
  dcr: "Unverified app",
  builtin: "Built into ctxflow",
};
const TONES: Record<OAuthClientOrigin, string> = {
  cimd: "border-success/40 bg-success/10 text-success",
  cli: "",
  dcr: "border-warning/40 bg-warning/10 text-warning",
  builtin: "",
};

const unbound = computed(
  () => props.origin === "cimd" && !props.redirectsBound,
);
</script>

<template>
  <Badge
    v-if="unbound"
    variant="outline"
    class="border-warning/40 bg-warning/10 text-warning"
    >Unverified redirect</Badge
  >
  <Badge v-else variant="outline" :class="TONES[origin]">{{
    LABELS[origin]
  }}</Badge>
</template>
