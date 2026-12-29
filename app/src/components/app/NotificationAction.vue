<script setup lang="ts">
/** One action of a notification: a path opens in the app, an https URL in a new tab. */
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { Button } from "@/components/ui/button";
import type { NotificationItemData } from "@/lib/notification-view";

const props = defineProps<{
  action: NotificationItemData["actions"][number];
  testid: string;
}>();

const emit = defineEmits<{
  /** A path of the app was followed. */
  navigate: [];
}>();

const inApp = computed(() => props.action.href.startsWith("/"));
</script>

<template>
  <Button as-child size="sm" variant="outline" class="h-6 px-2 text-xs">
    <RouterLink
      v-if="inApp"
      :to="action.href"
      :data-testid="testid"
      @click="emit('navigate')"
      >{{ action.label }}</RouterLink
    >
    <a
      v-else
      :href="action.href"
      target="_blank"
      rel="noopener noreferrer"
      :data-testid="testid"
      >{{ action.label }}<span class="sr-only">(opens in a new tab)</span></a
    >
  </Button>
</template>
