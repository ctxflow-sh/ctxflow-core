<script setup lang="ts">
/**
 * App-wide notice about the version of the server. Shown to instance admins only; the parent decides
 * who. Only the plain "newer version" notice can be closed, until there is a newer one. The
 * destructive tone (a high or critical vulnerability) also colors the border and the title.
 */
import { X } from "@lucide/vue";
import { useStorage } from "@vueuse/core";
import { computed } from "vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import type { VersionNotice } from "@/lib/version-view";

const props = defineProps<{ notice: VersionNotice }>();

const dismissed = useStorage(
  () => `version-banner-dismissed:${props.notice.dismissFor ?? ""}`,
  false,
  undefined,
  { writeDefaults: false },
);
const visible = computed(
  () => props.notice.dismissFor === null || !dismissed.value,
);
/** Closes the notice and gives focus to the main region, as the skip link does. */
function dismiss(): void {
  dismissed.value = true;
  document.getElementById("main-content")?.focus();
}
</script>

<template>
  <Alert
    v-if="visible"
    :variant="notice.tone === 'destructive' ? 'destructive' : 'default'"
    :status="notice.tone"
    :role="notice.state === 'outdated' ? 'status' : 'alert'"
    :class="[
      'flex min-h-8 flex-wrap items-center gap-x-3 gap-y-0 rounded-none border-x-0 border-t-0 px-4 py-1 text-[13px]',
      notice.tone === 'destructive' ? 'border-destructive/50' : '',
    ]"
    :data-testid="`version-banner-${notice.state}`"
  >
    <div class="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2">
      <AlertTitle class="line-clamp-none min-h-0">{{
        notice.title
      }}</AlertTitle>
      <AlertDescription class="block text-[13px]">{{
        notice.text
      }}</AlertDescription>
    </div>
    <!-- Below sm the links take their own row, aligned with the text (past the dot and its gap). -->
    <div class="flex w-full items-center gap-2 py-1 pl-5 sm:w-auto sm:p-0">
      <Button
        v-for="link in notice.links"
        :key="link.kind"
        as="a"
        :href="link.href"
        target="_blank"
        rel="noopener noreferrer"
        size="sm"
        variant="outline"
        class="h-6 px-2 text-xs"
        :data-testid="`version-banner-${link.kind}`"
      >
        {{ link.label }}
      </Button>
      <Button
        v-if="notice.dismissFor !== null"
        size="icon"
        variant="ghost"
        class="ml-auto size-6 sm:ml-0"
        aria-label="Dismiss until the next release"
        data-testid="version-banner-dismiss"
        @click="dismiss"
      >
        <X />
      </Button>
    </div>
  </Alert>
</template>
