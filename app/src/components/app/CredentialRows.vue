<script setup lang="ts">
/**
 * Service keys or personal access tokens as rows: state dot, name, the start of the secret and,
 * for a service key, its role and scope; then the state (in use, never used, expired, revoked),
 * the expiry and Revoke. Live credentials come first, revoked and expired ones last. Without
 * `canRevoke` the Revoke buttons are shown disabled and point to `revokeNoteId`, when there is one.
 */
import { computed } from "vue";
import { Badge } from "@/components/ui/badge";
import QueryState from "@/components/app/QueryState.vue";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { useClientNow } from "@/composables/useClientNow";
import { formatAgo } from "@/lib/api-keys";
import { formatDay } from "@/lib/format";
import { TONE_TEXT, type StateTone } from "@/lib/state-tone";
import type {
  CredentialsPersonalToken as PersonalTokenSummary,
  CredentialsServiceKey as ServiceKeySummary,
} from "@/generated/api/types.gen";

type Credential = ServiceKeySummary | PersonalTokenSummary;

const props = defineProps<{
  /** The read of the list: while it runs the rows are skeletons, when it fails Try again shows. */
  pending: boolean;
  error: unknown;
  rows: readonly Credential[];
  /** Prefix of the `data-testid`s: `service-key` or `personal-token`. */
  testid: string;
  emptyText: string;
  canRevoke: boolean;
  /** Id of the element that says why Revoke is disabled. */
  revokeNoteId?: string;
  /** Where a credential reaches, for the scope line (a service key's project, a token's organization). */
  scopeOf: (row: Credential) => string | null;
}>();
defineEmits<{ revoke: [row: Credential]; retry: [] }>();

const now = useClientNow();

interface RowView {
  row: Credential;
  live: boolean;
  text: string;
  tone: StateTone;
  dot: string;
  detail: string | null;
}

function expired(row: Credential): boolean {
  return (
    row.expiresAt !== null &&
    now.value !== null &&
    Date.parse(row.expiresAt) <= now.value
  );
}

function viewOf(row: Credential): RowView {
  const ago = (iso: string): string =>
    now.value === null ? formatDay(iso) : formatAgo(iso, now.value);
  if (row.revokedAt !== null)
    return {
      row,
      live: false,
      text: `revoked ${formatDay(row.revokedAt)}`,
      tone: "neutral",
      dot: "bg-muted-foreground/40",
      detail: null,
    };
  if (row.expiresAt !== null && expired(row))
    return {
      row,
      live: false,
      text: `expired ${formatDay(row.expiresAt)}`,
      tone: "neutral",
      dot: "bg-muted-foreground/40",
      detail: null,
    };
  const expiry =
    row.expiresAt === null
      ? "no expiry"
      : `expires ${formatDay(row.expiresAt)}`;
  if (row.lastUsedAt === null)
    return {
      row,
      live: true,
      text: "never used",
      tone: "neutral",
      dot: "border-2 border-muted-foreground/60",
      detail: expiry,
    };
  return {
    row,
    live: true,
    text: `in use · ${ago(row.lastUsedAt)}`,
    tone: "ok",
    dot: "bg-success",
    detail: expiry,
  };
}

/** Live credentials first, then the quiet ones; the order of the server (newest first) inside each half. */
const views = computed(() => {
  const all = props.rows.map(viewOf);
  return [...all.filter((v) => v.live), ...all.filter((v) => !v.live)];
});
</script>

<template>
  <QueryState :pending="pending" :error="error" @retry="$emit('retry')">
    <template #loading>
      <div
        class="flex flex-col gap-2 px-3.5 py-3"
        :data-testid="`${testid}-loading`"
        aria-busy="true"
      >
        <span class="sr-only">Loading…</span>
        <Skeleton v-for="n in 3" :key="n" class="h-14 w-full" />
      </div>
    </template>
    <ul class="divide-y divide-border" :data-testid="`${testid}-rows`">
      <li
        v-if="views.length === 0"
        class="px-3.5 py-3 text-sm text-muted-foreground"
        :data-testid="`${testid}-rows-none`"
      >
        {{ emptyText }}
      </li>
      <li
        v-for="v in views"
        :key="v.row.id"
        class="grid grid-cols-[0.75rem_minmax(0,1fr)_auto] items-center gap-x-3 px-3.5 py-2"
        :data-testid="`${testid}-row-${v.row.id}`"
        :data-tone="v.tone"
      >
        <span :class="['size-2 rounded-full', v.dot]" aria-hidden="true" />
        <div class="flex min-w-0 flex-col gap-0.5">
          <div class="flex flex-wrap items-center gap-x-2 gap-y-0.5">
            <span
              :class="[
                'truncate text-sm font-medium',
                !v.live && 'text-muted-foreground',
              ]"
              :data-testid="`${testid}-name-${v.row.id}`"
              >{{ v.row.name }}</span
            >
            <code
              v-if="v.row.start"
              class="font-mono text-xs text-muted-foreground"
              >{{ v.row.start }}…</code
            >
            <Badge
              v-if="'role' in v.row"
              variant="outline"
              :data-testid="`${testid}-role-${v.row.id}`"
              >{{ v.row.role }}</Badge
            >
          </div>
          <p class="text-[13px] text-muted-foreground">
            <template v-if="scopeOf(v.row) !== null">
              <span :data-testid="`${testid}-scope-${v.row.id}`">{{
                scopeOf(v.row)
              }}</span>
              ·
            </template>
            <span
              :class="TONE_TEXT[v.tone]"
              :data-testid="`${testid}-state-${v.row.id}`"
              >{{ v.text }}</span><template v-if="v.detail">
              · {{ v.detail }}</template
            >
          </p>
        </div>
        <span class="flex justify-end">
          <Button
            v-if="v.live && (canRevoke || revokeNoteId)"
            variant="outline"
            size="sm"
            :class="canRevoke && 'border-destructive/50 text-destructive'"
            :disabled="!canRevoke"
            :aria-describedby="canRevoke ? undefined : revokeNoteId"
            :data-testid="`${testid}-revoke-${v.row.id}`"
            @click="$emit('revoke', v.row)"
            >Revoke</Button
          >
        </span>
      </li>
    </ul>
  </QueryState>
</template>
