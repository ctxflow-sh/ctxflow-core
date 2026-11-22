<script setup lang="ts">
/** Mockup: tool calls per end user. */
import ActionsSummary from "@/components/views/ActionsSummary.vue";
import ActionsTable from "@/components/views/ActionsTable.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import UnavailableBanner from "@/components/views/UnavailableBanner.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import StateSwitcher from "@/components/design/StateSwitcher.vue";
import { Input } from "@/components/ui/input";
import {
  ACTIONS,
  ACTIONS_SUMMARY,
  hasSignals,
  missingSignals,
} from "@/design/fixtures";

useHead({ title: "Actions per user · design · ctxflow" });
const { state, caps, to } = useDesignState();

const available = computed(() => hasSignals(caps.value, ["S2", "S3"]));
const user = ref("");
const rows = computed(() =>
  ACTIONS.filter((a) => a.principalRef.includes(user.value)),
);
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <ViewHeader
      eyebrow="Observe · prod"
      title="Actions per user"
      description="Tool calls made on behalf of each end user. Identity is the user id as the agent sent it; it is not verified."
    />
    <StateSwitcher :state="state" />
    <EnvironmentGate :state="state" :caps="caps" keys-href="/projects">
      <UnavailableBanner
        v-if="!available"
        what="Actions per user"
        :missing="missingSignals(caps, ['S2', 'S3'])"
        testid="unavailable-actions"
      />
      <template v-else>
        <ActionsSummary :summary="ACTIONS_SUMMARY" class="mb-6" />
        <div class="mb-4 w-56">
          <Input
            v-model="user"
            placeholder="Filter by end user"
            class="h-9 font-mono text-[13px]"
            data-testid="actions-filter-user"
          />
        </div>
        <ActionsTable :rows="rows" :turn-to="() => to('/design/turn')" />
        <p
          class="pt-3 text-sm text-muted-foreground"
          data-testid="actions-count"
        >
          Showing {{ rows.length }} of {{ ACTIONS_SUMMARY.total }} tool calls ·
          newest first
        </p>
      </template>
    </EnvironmentGate>
  </div>
</template>
