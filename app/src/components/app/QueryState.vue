<script setup lang="ts">
/**
 * The loading / error / empty / content states of a page that reads data (there is no server
 * render to wait for, so every page shows them). While `pending` it shows the `loading` slot (a
 * settings skeleton by default); on `error` an error page with Try again (a 404 or 400 reads
 * "not found"); when `empty` the `empty` slot; else the content. Pass the flags of a query:
 * `<QueryState :pending="q.isPending.value" :error="q.error.value" @retry="q.refetch()">`.
 */
import { computed } from "vue";
import ErrorPage from "@/components/app/ErrorPage.vue";
import SettingsSkeleton from "@/components/app/SettingsSkeleton.vue";
import { errorMessage, errorStatus, isNotFound } from "@/lib/errors";

const props = defineProps<{
  pending: boolean;
  error: unknown;
  /** The read succeeded and has nothing to show. */
  empty?: boolean;
  /** The state fills the page (not a panel inside an edge-to-edge page): an error gets the page padding. */
  page?: boolean;
}>();
defineEmits<{ retry: [] }>();

const statusCode = computed(() =>
  isNotFound(props.error) ? 404 : (errorStatus(props.error) ?? 500),
);
const message = computed(() =>
  errorMessage(props.error, "The page could not be loaded."),
);
</script>

<template>
  <div class="contents">
    <slot v-if="pending" name="loading"><SettingsSkeleton /></slot>
    <div v-else-if="error" :class="page && 'px-4 py-4 sm:px-6'">
      <ErrorPage
        inline
        :status-code="statusCode"
        :message="message"
        @retry="$emit('retry')"
      />
    </div>
    <slot v-else-if="empty" name="empty" />
    <slot v-else />
  </div>
</template>
