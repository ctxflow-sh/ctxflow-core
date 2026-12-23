<script setup lang="ts">
/** The success notice on screen, as a bar at the top of a page. Not on /login, where the login card shows it as a block. */
import { computed } from "vue";
import { useRoute } from "vue-router";
import SuccessNotice from "@/components/app/SuccessNotice.vue";
import { currentNotice, dismissNotice } from "@/lib/notice";

const route = useRoute();
const shown = computed(() =>
  route.path === "/login" ? null : currentNotice.value,
);
</script>

<template>
  <SuccessNotice
    v-if="shown"
    :title="shown.title"
    :detail="shown.detail"
    :testid="shown.testid"
    @close="dismissNotice"
  />
</template>
