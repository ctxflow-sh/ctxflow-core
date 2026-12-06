<script setup lang="ts">
/**
 * The confirmation of "Delete now": irreversible, so the user types the name. The consequences are
 * fixed text; extra detail (an impact summary) goes in the default slot. Presentational: the
 * parent owns the request and sets `loading`.
 */
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { PURGE_GRACE_DAYS } from "@/lib/account-data";

defineProps<{
  /** Lower-case singular noun: `project`. */
  noun: string;
  name: string;
  /** What goes with it, in a short phrase: `its environments, data and API keys`. */
  lost: string;
  loading?: boolean;
  /** Prefix of the test ids. */
  testid?: string;
}>();
const open = defineModel<boolean>("open", { required: true });
defineEmits<{ confirm: [] }>();
</script>

<template>
  <ConfirmDialog
    v-model:open="open"
    :title="`Delete ${noun} “${name}” now?`"
    :expected="name"
    :confirm-label="`Delete ${noun} now`"
    loading-label="Purging…"
    :loading="loading"
    :testid="testid ?? 'purge-now'"
    @confirm="$emit('confirm')"
  >
    <Alert
      variant="destructive"
      status="destructive"
      :data-testid="`${testid ?? 'purge-now'}-warning`"
    >
      <AlertTitle class="font-medium">This cannot be undone</AlertTitle>
      <AlertDescription>
        <p>
          Deleting now skips the {{ PURGE_GRACE_DAYS }}-day grace period.
          <strong class="text-foreground">{{ name }}</strong> and {{ lost }} are
          erased for good, and nothing can restore them.
        </p>
      </AlertDescription>
    </Alert>
    <slot />
  </ConfirmDialog>
</template>
