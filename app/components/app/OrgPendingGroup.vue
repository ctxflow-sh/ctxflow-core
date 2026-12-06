<script setup lang="ts">
/**
 * The "Pending deletion" group of the organization switcher: each organization in its grace period
 * with the time left, as a link to its page. Rendered inside a `DropdownMenuContent`.
 */
import { TimerResetIcon } from "@lucide/vue";
import {
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
} from "@/components/ui/dropdown-menu";
import { formatTimeLeft } from "@/lib/format";

const props = defineProps<{
  organizations: {
    id: string;
    name: string;
    purgeAfter: string;
    /** "Delete now" was confirmed: "Purging…" replaces the time left. */
    purging?: boolean;
  }[];
  /** Current time in ms; defaults to the browser clock after mount (no time left before). */
  now?: number;
}>();

const clientNow = useClientNow();
const left = (purgeAfter: string): string | null =>
  formatTimeLeft(purgeAfter, props.now ?? clientNow.value);
</script>

<template>
  <template v-if="organizations.length">
    <DropdownMenuSeparator />
    <DropdownMenuGroup>
      <DropdownMenuLabel
        class="flex items-center gap-1.5 text-destructive"
        data-testid="org-pending-label"
      >
        <TimerResetIcon class="size-3.5" aria-hidden="true" />
        Pending deletion
      </DropdownMenuLabel>
      <DropdownMenuItem
        v-for="o in organizations"
        :key="o.id"
        as-child
        :data-testid="`org-pending-${o.id}`"
      >
        <NuxtLink
          :to="`/pending-organization/${encodeURIComponent(o.id)}`"
          class="gap-2 border-l-2 border-destructive/60 text-muted-foreground"
        >
          <span
            class="flex-1 truncate line-through decoration-destructive/60"
            >{{ o.name }}</span
          >
          <span
            v-if="o.purging"
            class="shrink-0 text-xs font-medium text-destructive"
            :data-testid="`org-pending-purging-${o.id}`"
            >Purging…</span
          >
          <span
            v-else-if="left(o.purgeAfter)"
            class="shrink-0 text-xs font-medium text-destructive"
            >{{ left(o.purgeAfter) }}</span
          >
        </NuxtLink>
      </DropdownMenuItem>
    </DropdownMenuGroup>
  </template>
</template>
