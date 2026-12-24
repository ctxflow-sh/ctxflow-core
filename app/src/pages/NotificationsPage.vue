<script setup lang="ts">
/** Every notification of the signed-in user: inbox and archived, narrowed by severity and unread. */
import { useTitle } from "@vueuse/core";
import { computed, ref, useTemplateRef } from "vue";
import EdgePage from "@/components/app/EdgePage.vue";
import NotificationList from "@/components/app/NotificationList.vue";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  useNotificationActions,
  useNotificationList,
} from "@/composables/useNotifications";
import type { ListView } from "@/composables/useUndoRows";
import {
  SEVERITIES,
  SEVERITY_VIEW,
  type NotificationSeverity,
} from "@/lib/notification-view";

useTitle("Notifications · ctxflow");

const box = ref<"inbox" | "archived">("inbox");
/** "all" stands for no severity filter: a select cannot hold an empty value. */
const severity = ref<NotificationSeverity | "all">("all");
const unreadOnly = ref(false);
const view = computed<ListView>(() => ({
  box: box.value,
  ...(severity.value === "all" ? {} : { severity: severity.value }),
  unread: unreadOnly.value,
}));

const { items, pending, error, hasMore, loadingMore, loadMore, refetch } =
  useNotificationList(
    computed(() => ({
      box: box.value,
      ...(severity.value === "all" ? {} : { severity: severity.value }),
      ...(unreadOnly.value ? { unread: true } : {}),
    })),
  );
const { readAll } = useNotificationActions();
const heading = useTemplateRef("heading");
const emptyText = computed(() => {
  if (severity.value !== "all" || unreadOnly.value) {
    return "No notifications match these filters.";
  }
  return box.value === "inbox" ? "No notifications." : "Nothing is archived.";
});
</script>

<template>
  <EdgePage data-testid="notifications-page">
    <div
      class="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-border px-3.5 py-2"
    >
      <h1
        ref="heading"
        class="text-base font-semibold outline-none focus-visible:ring-2 focus-visible:ring-ring"
        tabindex="-1"
      >
        Notifications
      </h1>
      <Tabs v-model="box">
        <TabsList>
          <TabsTrigger value="inbox" data-testid="notifications-tab-inbox"
            >Inbox</TabsTrigger
          >
          <TabsTrigger value="archived" data-testid="notifications-tab-archived"
            >Archived</TabsTrigger
          >
        </TabsList>
      </Tabs>
      <span class="flex-1" />
      <Label for="notifications-severity" class="sr-only">Severity</Label>
      <Select v-model="severity">
        <SelectTrigger
          id="notifications-severity"
          size="sm"
          class="w-40"
          data-testid="notifications-filter-severity"
        >
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value="all">All severities</SelectItem>
          <SelectItem v-for="s in SEVERITIES" :key="s" :value="s">{{
            SEVERITY_VIEW[s].label
          }}</SelectItem>
        </SelectContent>
      </Select>
      <Label class="flex items-center gap-2 text-sm font-normal">
        <Checkbox
          v-model="unreadOnly"
          data-testid="notifications-filter-unread"
        />
        Unread only
      </Label>
      <Button
        size="sm"
        variant="outline"
        data-testid="notifications-mark-all-read"
        @click="readAll"
        >Mark all as read</Button
      >
    </div>
    <div class="w-full max-w-3xl">
      <NotificationList
        :view="view"
        :items="items"
        :pending="pending"
        :error="error"
        :empty-text="emptyText"
        @retry="refetch"
        @emptied="heading?.focus()"
      />
      <div v-if="hasMore" class="px-3 py-3">
        <Button
          size="sm"
          variant="outline"
          :disabled="loadingMore"
          data-testid="notifications-load-more"
          @click="loadMore"
          >Load more</Button
        >
      </div>
    </div>
  </EdgePage>
</template>
