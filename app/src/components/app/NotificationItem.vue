<script setup lang="ts">
/** One notification with its actions, in the bell panel and on the notifications page. */
import { Archive, ArchiveRestore, Mail, MailOpen, Trash2 } from "@lucide/vue";
import { computed } from "vue";
import NotificationAction from "@/components/app/NotificationAction.vue";
import NotificationResend from "@/components/app/NotificationResend.vue";
import { Button } from "@/components/ui/button";
import { formatAgo } from "@/lib/api-keys";
import {
  BLOCKING_REASON,
  SEVERITY_VIEW,
  hiddenUntil,
  type NotificationItemData,
} from "@/lib/notification-view";

const props = defineProps<{
  item: NotificationItemData;
  /** Now in ms; null until the client clock is read. */
  now: number | null;
}>();

const emit = defineEmits<{
  read: [read: boolean];
  archive: [archived: boolean];
  delete: [];
  /** An action of the item was followed inside the app. */
  navigate: [];
}>();

const severity = computed(() => SEVERITY_VIEW[props.item.severity]);
const actions = computed(() => {
  const { read, archived, blocking } = props.item;
  // `key` names the button, so the one that was clicked stays (and keeps the focus) when its action changes.
  const readToggle = {
    key: "read",
    id: read ? "mark-unread" : "mark-read",
    label: read ? "Mark unread" : "Mark read",
    icon: read ? Mail : MailOpen,
    run: () => emit("read", !read),
  };
  if (blocking) return [readToggle];
  return [
    readToggle,
    {
      key: "archive",
      id: archived ? "unarchive" : "archive",
      label: archived ? "Unarchive" : "Archive",
      icon: archived ? ArchiveRestore : Archive,
      run: () => emit("archive", !archived),
    },
    {
      key: "delete",
      id: "delete",
      label: "Delete",
      icon: Trash2,
      run: () => emit("delete"),
    },
  ];
});
</script>

<template>
  <li
    class="flex items-start gap-2.5 border-b border-border px-3 py-2.5 outline-none last:border-b-0 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
    tabindex="-1"
    :data-ref="item.ref"
    :data-testid="`notification-item-${item.kind}`"
    :data-unread="!item.read"
    :data-severity="item.severity"
  >
    <span
      aria-hidden="true"
      class="mt-1.5 size-2 shrink-0 rounded-full"
      :class="item.read ? 'bg-transparent' : 'bg-primary'"
    />
    <component
      :is="severity.icon"
      class="mt-0.5 size-4 shrink-0"
      :class="severity.class"
      aria-hidden="true"
    />
    <div class="min-w-0 flex-1">
      <p class="text-sm" :class="item.read ? '' : 'font-semibold'">
        <span class="sr-only"
          >{{ severity.label }}{{ item.read ? "" : ", unread" }}: </span
        >{{ item.title
        }}<span
          v-if="item.occurrences > 1"
          class="ml-1.5 font-mono text-xs text-muted-foreground"
          >×{{ item.occurrences }}</span
        >
      </p>
      <p
        v-if="item.body"
        class="text-[13px] wrap-break-word text-muted-foreground"
      >
        {{ item.body }}
      </p>
      <p
        v-if="item.archived && hiddenUntil(item)"
        class="text-[13px] text-muted-foreground"
        data-testid="notification-hidden-until"
      >
        {{ hiddenUntil(item) }}
      </p>
      <div class="mt-1 flex flex-wrap items-center gap-1">
        <span
          v-if="item.type === 'event' && now !== null"
          class="mr-1 font-mono text-xs text-muted-foreground"
          >{{ formatAgo(item.lastAt, now) }}</span
        >
        <span
          v-if="item.resolvedAt"
          class="mr-1 text-xs font-medium text-muted-foreground"
          data-testid="notification-resolved"
          >Resolved</span
        >
        <NotificationAction
          v-for="itemAction in item.actions"
          :key="itemAction.label"
          :action="itemAction"
          testid="notification-action"
          @navigate="emit('navigate')"
        />
        <NotificationResend v-if="item.kind === 'email.unverified'" />
        <!-- One group, so the buttons wrap together under the actions on a narrow screen. -->
        <span class="ml-auto flex items-center gap-1">
          <span
            v-if="item.blocking && BLOCKING_REASON[item.kind]"
            class="text-xs text-muted-foreground"
            data-testid="notification-blocking-reason"
            >{{ BLOCKING_REASON[item.kind] }}</span
          >
          <Button
            v-for="action in actions"
            :key="action.key"
            size="icon"
            variant="ghost"
            class="size-7 text-muted-foreground"
            :aria-label="action.label"
            :title="action.label"
            :data-testid="`notification-${action.id}`"
            @click="action.run"
          >
            <component :is="action.icon" />
          </Button>
        </span>
      </div>
    </div>
  </li>
</template>
