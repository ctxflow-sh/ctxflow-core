<script setup lang="ts">
/** App-wide notice about the license. Shown to instance admins only; the parent decides who. */
import { Button } from "@/components/ui/button";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import type { LicenseBannerKind } from "@/lib/license-view";

defineProps<{ kind: LicenseBannerKind; date: string }>();

const emit = defineEmits<{ action: [] }>();

const COPY: Record<LicenseBannerKind, { title: string; body: string }> = {
  sub_end: {
    title: "Your subscription ends soon",
    body: "It ends on {date}. Renew to keep paid features.",
  },
  grace: {
    title: "License not renewed",
    body: "Paid features stop on {date}. Check the connection or renew now.",
  },
  expired: {
    title: "License expired",
    body: "Paid features are off since {date}. Your data and ingest are not affected.",
  },
};
</script>

<template>
  <Alert
    :status="kind === 'expired' ? 'destructive' : 'warning'"
    class="flex min-h-8 flex-wrap items-center gap-x-3 gap-y-0 rounded-none border-x-0 border-t-0 px-4 py-1 text-[13px]"
    :data-testid="`license-banner-${kind}`"
  >
    <div class="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2">
      <AlertTitle class="line-clamp-none min-h-0">{{
        COPY[kind].title
      }}</AlertTitle>
      <AlertDescription class="block text-[13px]">{{
        COPY[kind].body.replace("{date}", date)
      }}</AlertDescription>
    </div>
    <Button
      size="sm"
      variant="outline"
      class="h-6 px-2 text-xs"
      data-testid="license-banner-action"
      @click="emit('action')"
    >
      View license
    </Button>
  </Alert>
</template>
