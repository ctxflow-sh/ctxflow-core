<script setup lang="ts">
/** The bell of the top bar: the unread count, and the panel as a popover from 768 px and a full-screen sheet below. */
import { Bell } from "@lucide/vue";
import { useMediaQuery } from "@vueuse/core";
import { computed, ref, watch } from "vue";
import { useRoute } from "vue-router";
import NotificationPanel from "@/components/app/NotificationPanel.vue";
import { Button } from "@/components/ui/button";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetTitle,
  SheetTrigger,
} from "@/components/ui/sheet";
import { useNotificationSummary } from "@/composables/useNotifications";
import { bellCount } from "@/lib/notification-view";

const { summary } = useNotificationSummary();
const unread = computed(() => summary.value?.unread ?? 0);
const critical = computed(() => (summary.value?.critical ?? 0) > 0);
const label = computed(() =>
  unread.value === 0
    ? "Notifications"
    : `Notifications, ${unread.value} unread`,
);
const wide = useMediaQuery("(min-width: 768px)");
const open = ref(false);
const route = useRoute();
watch(
  () => route.fullPath,
  () => (open.value = false),
);
</script>

<template>
  <component :is="wide ? Popover : Sheet" v-model:open="open">
    <component :is="wide ? PopoverTrigger : SheetTrigger" as-child>
      <Button
        size="icon"
        variant="ghost"
        class="relative size-8 shrink-0"
        :aria-label="label"
        data-testid="notification-bell"
      >
        <Bell />
        <span
          v-if="unread > 0"
          class="absolute -top-0.5 -right-0.5 min-w-4 rounded-full bg-primary px-1 text-center font-mono text-[10px] leading-4 text-primary-foreground"
          aria-hidden="true"
          data-testid="notification-bell-count"
          >{{ bellCount(unread) }}</span
        >
        <span
          v-if="critical"
          class="absolute right-0.5 bottom-0.5 size-2 rounded-full bg-destructive"
          aria-hidden="true"
          data-testid="notification-bell-critical"
        />
      </Button>
    </component>
    <PopoverContent
      v-if="wide"
      align="end"
      class="flex max-h-[min(32rem,70svh)] w-[380px] flex-col p-0"
      aria-label="Notifications"
    >
      <NotificationPanel @close="open = false" />
    </PopoverContent>
    <SheetContent v-else class="w-full gap-0 border-l-0 sm:max-w-none">
      <SheetTitle class="sr-only">Notifications</SheetTitle>
      <SheetDescription class="sr-only"
        >The latest notifications</SheetDescription
      >
      <NotificationPanel @close="open = false" />
    </SheetContent>
  </component>
</template>
