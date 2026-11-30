<script setup lang="ts">
/**
 * "served -> now" line of a chunk (R4 H9): the version and hash the agent was served, the state
 * the source had at the retrieval when it differs, and the state it has now (or "deleted").
 * Staleness is judged at the retrieval time; this line only tells how far the source moved on.
 */
import { ArrowRight, Trash2 } from "@lucide/vue";
import {
  DECLARED_SOURCE_HASH,
  DECLARED_SOURCE_VERSION,
} from "#shared/agent-read";
import type { ContextItemView } from "#shared/agent-read";
import { formatDateTime, shortHash, versionLabel } from "@/lib/format";
import type { VersionFacts } from "#shared/lineage";

const props = defineProps<{ item: ContextItemView }>();

const served = computed(() => ({
  version: props.item.declaredC1?.[DECLARED_SOURCE_VERSION] || null,
  hash: props.item.declaredC1?.[DECLARED_SOURCE_HASH] || null,
}));
const l = computed(() => props.item.lineage);
const latest = computed(() => l.value.latest);

/**
 * The source now is not what the agent was served: by hash when both are known, else by version.
 * When the span declares neither, the state at t (`published`) is the reference; when nothing is
 * comparable, movement is not inferred. A stale item always shows the line.
 */
const moved = computed(() => {
  const now = latest.value;
  if (now === null) return false;
  if (now.deleted || l.value.sourceState === "stale") return true;
  const ref =
    served.value.hash === null && served.value.version === null
      ? l.value.published
      : served.value;
  if (now.hash !== null && ref.hash !== null) return now.hash !== ref.hash;
  return (
    now.version !== null && ref.version !== null && now.version !== ref.version
  );
});

/** The state at t is a third state, different from both the served one and the current one. */
const atT = computed(() => {
  const p = l.value.published;
  const now = latest.value;
  if (now === null || now.deleted || p.hash === null) return null;
  const sameAsServed = p.hash === served.value.hash;
  const sameAsNow = p.hash === now.hash;
  return sameAsServed || sameAsNow ? null : p;
});

/** The newest observation is after the retrieval: only then is "changed after" a known fact. */
const laterThanT = computed(() => {
  const now = latest.value;
  return (
    now !== null &&
    l.value.t !== null &&
    Date.parse(now.observedAt) > Date.parse(l.value.t)
  );
});

const stale = computed(() => l.value.sourceState === "stale");
const known = computed(() => latest.value !== null);
const tone = computed(() =>
  stale.value
    ? "border-destructive/40 bg-destructive/5"
    : "border-border bg-muted/30",
);

/** `v1 · 8a1f03c9`, `v3 · hash not visible at N1`, or `no version`: the version label, then the hash. */
function label(
  version: string | null,
  facts: VersionFacts | null,
  hash: string | null,
  level?: string,
): string {
  const v = versionLabel(version, facts, l.value.versionsLookedUp);
  if (hash !== null) return `${v} · ${shortHash(hash)}`;
  return level === "N1" ? `${v} · no hash at N1` : `${v} · no hash`;
}
</script>

<template>
  <p
    v-if="
      !known &&
      l.sourceReasonCode !== 'no_source_id' &&
      l.sourceReasonCode !== 'no_source_signal'
    "
    class="mt-1.5 text-xs text-muted-foreground"
    data-testid="latest-unknown"
  >
    Current version: not known, no read of the source was seen.
  </p>
  <div
    v-else-if="known && moved && latest"
    :class="[
      'mt-1.5 flex w-fit max-w-full flex-wrap items-center gap-x-2 gap-y-1 rounded-md border px-2.5 py-1.5 font-mono text-xs',
      tone,
    ]"
    data-testid="latest-line"
    :data-stale="stale"
    :data-deleted="latest.deleted"
  >
    <span class="text-muted-foreground">served</span>
    <span data-testid="latest-served">{{
      label(served.version, props.item.version, served.hash)
    }}</span>
    <ArrowRight class="size-3.5 text-muted-foreground" aria-hidden="true" />
    <template v-if="atT">
      <span class="text-muted-foreground">at retrieval</span>
      <span data-testid="latest-at-t">{{
        label(atT.version, atT.versionFacts, atT.hash, atT.level ?? undefined)
      }}</span>
      <ArrowRight class="size-3.5 text-muted-foreground" aria-hidden="true" />
    </template>
    <span class="text-muted-foreground">now</span>
    <span
      v-if="latest.deleted"
      class="inline-flex items-center gap-1 font-medium text-destructive"
      data-testid="latest-now"
      ><Trash2 class="size-3" aria-hidden="true" /> deleted</span
    >
    <span v-else class="font-medium" data-testid="latest-now">{{
      label(latest.version, latest.versionFacts, latest.hash, latest.level)
    }}</span>
    <span class="text-muted-foreground" data-testid="latest-observed"
      >· {{ latest.deleted ? "deleted" : "seen" }}
      {{ formatDateTime(latest.observedAt) }} UTC</span
    >
    <span
      v-if="l.sourceState === 'current' && laterThanT"
      class="font-sans text-muted-foreground"
      data-testid="latest-not-stale-note"
      >· changed after the retrieval, so not stale at that time</span
    >
  </div>
</template>
