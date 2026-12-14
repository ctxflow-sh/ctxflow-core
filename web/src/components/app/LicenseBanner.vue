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
    class="flex flex-wrap items-center gap-x-3 rounded-none border-x-0 border-t-0 py-2.5"
    :data-testid="`license-banner-${kind}`"
  >
    <div class="min-w-0 flex-1">
      <AlertTitle>{{ COPY[kind].title }}</AlertTitle>
      <AlertDescription>{{
        COPY[kind].body.replace("{date}", date)
      }}</AlertDescription>
    </div>
    <Button
      size="sm"
      variant="outline"
      data-testid="license-banner-action"
      @click="emit('action')"
    >
      View license
    </Button>
  </Alert>
</template>
