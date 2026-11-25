<script setup lang="ts">
/**
 * Tool calls of a turn in the chunk-row language (M2): `name · status · duration`, a failed call
 * in red. Where it ran, the error message and the span ids live in the expandable detail.
 */
import { ChevronRight, Wrench } from "@lucide/vue";
import CopyId from "@/components/app/CopyId.vue";
import { formatMs, type CallRow } from "@/design/ux-turn";

const props = defineProps<{ rows: CallRow[]; defaultOpen?: number | null }>();

const open = ref(
  new Set<number>(props.defaultOpen == null ? [] : [props.defaultOpen]),
);
function toggle(id: number): void {
  const next = new Set(open.value);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  open.value = next;
}
</script>

<template>
  <ol
    class="divide-y divide-border rounded-lg border border-border bg-card"
    data-testid="call-rows"
  >
    <li
      v-for="c in rows"
      :key="c.id"
      data-testid="call-row"
      :data-status="c.status"
    >
      <button
        type="button"
        class="grid w-full grid-cols-[1.25rem_minmax(0,1fr)_auto_3.5rem_1rem] items-center gap-x-3 px-3 py-2.5 text-left outline-none hover:bg-accent/30 focus-visible:bg-accent/40 sm:px-4"
        :aria-expanded="open.has(c.id)"
        :aria-controls="`call-detail-${c.id}`"
        data-testid="call-toggle"
        @click="toggle(c.id)"
      >
        <Wrench
          :class="[
            'size-3.5',
            c.status === 'failed'
              ? 'text-destructive'
              : 'text-muted-foreground',
          ]"
          aria-hidden="true"
        />
        <span class="min-w-0 truncate" data-testid="call-name">{{
          c.name
        }}</span>
        <span
          :class="[
            'text-sm',
            c.status === 'failed'
              ? 'font-medium text-destructive'
              : 'text-success',
          ]"
          data-testid="call-status"
          >{{
            c.status === "failed" ? "Failed" : c.status === "ok" ? "OK" : ""
          }}</span
        >
        <span
          class="text-right text-sm text-muted-foreground tabular-nums"
          data-testid="call-duration"
          >{{ c.durationMs === null ? "" : formatMs(c.durationMs) }}</span
        >
        <ChevronRight
          :class="[
            'size-4 text-muted-foreground transition-transform',
            open.has(c.id) ? 'rotate-90' : '',
          ]"
          aria-hidden="true"
        />
      </button>
      <div
        v-if="open.has(c.id)"
        :id="`call-detail-${c.id}`"
        class="flex flex-col gap-2 border-t border-dashed border-border bg-muted/30 px-3 py-3 text-sm sm:pr-4 sm:pl-12"
        data-testid="call-detail"
      >
        <p v-if="c.message" class="text-destructive" data-testid="call-message">
          {{ c.message }}
        </p>
        <p class="text-muted-foreground">
          {{
            c.remote
              ? "Remote call: client and server side."
              : "Ran inside the agent."
          }}
        </p>
        <dl
          class="flex flex-wrap gap-x-5 gap-y-1 text-xs text-muted-foreground"
        >
          <div
            v-for="s in c.spans"
            :key="s.id"
            class="flex items-center gap-1.5"
          >
            <dt class="capitalize">{{ s.side }}</dt>
            <dd>
              <CopyId
                :value="String(s.id)"
                :label="`${s.side} call id`"
                :testid="`call-id-${s.id}`"
              />
            </dd>
          </div>
        </dl>
      </div>
    </li>
  </ol>
</template>
