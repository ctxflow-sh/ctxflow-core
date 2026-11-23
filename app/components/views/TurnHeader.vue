<script setup lang="ts">
/** Identity and numbers of one turn: who, which agent, when, how long, tokens, status. */
import type { TurnDetail } from "#shared/agent-read";
import CopyId from "@/components/app/CopyId.vue";
import { Badge } from "@/components/ui/badge";
import {
  formatDateTime,
  formatDuration,
  statusHint,
  statusLabel,
} from "@/lib/format";

defineProps<{ turn: TurnDetail }>();
</script>

<template>
  <div
    class="grid gap-x-8 gap-y-3 rounded-lg border border-border bg-card p-4 sm:grid-cols-2 lg:grid-cols-4"
    data-testid="turn-header"
  >
    <div>
      <p class="text-xs text-muted-foreground">End user</p>
      <p
        v-if="turn.principalRef"
        class="font-mono text-[13px]"
        data-testid="turn-user"
      >
        {{ turn.principalRef }}
      </p>
      <p
        v-else
        class="text-xs text-muted-foreground italic"
        data-testid="turn-user-missing"
      >
        no user id
      </p>
    </div>
    <div>
      <p class="text-xs text-muted-foreground">Agent · model</p>
      <p class="text-sm">
        {{ turn.agent?.name ?? turn.agent?.serviceName }}
        <span class="font-mono text-xs text-muted-foreground">{{
          turn.model
        }}</span>
      </p>
    </div>
    <div>
      <p class="text-xs text-muted-foreground">Started · duration</p>
      <p class="text-sm tabular-nums">
        {{ turn.startedAt ? formatDateTime(turn.startedAt) : "n/a" }}
        <span class="text-muted-foreground"
          >· {{ formatDuration(turn.startedAt, turn.endedAt) ?? "open" }}</span
        >
      </p>
    </div>
    <div>
      <p class="text-xs text-muted-foreground">Tokens in / out</p>
      <p class="text-sm tabular-nums" data-testid="turn-tokens">
        {{ turn.tokensIn ?? "n/a" }} / {{ turn.tokensOut ?? "n/a" }}
      </p>
    </div>
    <div class="flex items-center gap-2 sm:col-span-2 lg:col-span-4">
      <Badge
        :variant="
          turn.status === 'error'
            ? 'destructive'
            : turn.status === 'ok'
              ? 'soft'
              : 'outline'
        "
        :title="statusHint(turn.status)"
        data-testid="turn-status"
        >{{ statusLabel(turn.status) }}</Badge
      >
      <span
        class="text-xs text-muted-foreground"
        title="The OpenTelemetry trace of this turn: one trace is one turn."
        >trace</span
      >
      <CopyId :value="turn.traceId" label="trace id" testid="turn-trace" />
    </div>
  </div>
</template>
