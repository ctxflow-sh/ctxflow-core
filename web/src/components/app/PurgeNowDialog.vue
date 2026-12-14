<script setup lang="ts">
/**
 * The confirmation of "Delete now": irreversible, so the user types the name. The consequences are
 * fixed text, followed by what it takes with it (`ImpactSummary`) once it is read. Presentational: the
 * parent owns the request and sets `loading`.
 */
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import ImpactSummary from "@/components/app/ImpactSummary.vue";
import { PURGE_GRACE_DAYS, type DeleteImpact } from "@/lib/account-data";

defineProps<{
  /** Lower-case singular noun: `project`. */
  noun: string;
  name: string;
  /** What goes with it, in a short phrase: `its environments, data and API keys`. */
  lost: string;
  loading?: boolean;
  /** What the purge takes with it; null while it loads or when it could not be read. */
  impact?: DeleteImpact | null;
  /** `loading` blocks the confirm; `error` still allows it, with the fixed warning alone. */
  impactState?: "loading" | "ready" | "error";
  /** Current time in ms, for the last-ingest age; defaults to the browser clock. */
  now?: number | null;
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
    :confirm-disabled="impactState === 'loading'"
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
          erased for good, and no one can restore them.
        </p>
      </AlertDescription>
    </Alert>
    <p
      v-if="impactState === 'loading'"
      class="text-muted-foreground"
      :data-testid="`${testid ?? 'purge-now'}-impact-loading`"
    >
      Loading what this removes…
    </p>
    <ImpactSummary
      v-else-if="impact"
      :impact="impact"
      :now="now ?? Date.now()"
      immediate
      :includes-you="noun === 'organization'"
    />
  </ConfirmDialog>
</template>
