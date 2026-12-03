import type { ArtifactNode, ProvenanceGraph } from "#shared/provenance";
import { errorMessage } from "@/lib/errors";

/** Where a walk starts (the query of `GET .../provenance` without direction, depth and expand). */
export type ProvenanceStart =
  | { start: "item"; turn: string; call: string; rank: number }
  | { start: "run"; run: string }
  | { start: "artifact"; kind: string; ref: string; version?: string };

type Direction = "backward" | "forward";

/** Steps `Show more` adds to the depth, and the most the API allows. */
const DEPTH_STEP = 4;
const MAX_DEPTH = 12;
const DEFAULT_DEPTH = 6;

/**
 * Reads the provenance graph of `base` (null: nothing to read yet) and holds what the reader asked
 * of it: a node to re-centre on, the direction, a deeper walk and the groups opened. A new `base`
 * starts again. Only the latest request counts.
 */
export function useProvenanceGraph(
  environmentId: string,
  base: Ref<ProvenanceStart | null>,
  direction: Direction,
) {
  const centre = ref<ProvenanceStart | null>(null);
  const way = ref<Direction>(direction);
  const depth = ref(DEFAULT_DEPTH);
  const expanded = ref<string[]>([]);
  const graph = ref<ProvenanceGraph | null>(null);
  const error = ref<string | null>(null);
  const pending = ref(false);
  let latest = 0;

  const start = computed(() => centre.value ?? base.value);

  async function load(): Promise<void> {
    const from = start.value;
    if (from === null) return;
    const mine = ++latest;
    pending.value = true;
    error.value = null;
    try {
      const result = await $fetch<ProvenanceGraph>(
        `/api/environments/${encodeURIComponent(environmentId)}/provenance`,
        {
          query: {
            ...from,
            direction: way.value,
            depth: depth.value,
            expand:
              expanded.value.length === 0
                ? undefined
                : expanded.value.join(","),
          },
        },
      );
      if (mine === latest) graph.value = result;
    } catch (e) {
      if (mine === latest) {
        graph.value = null;
        error.value = errorMessage(e, "Could not load the chain.");
      }
    } finally {
      if (mine === latest) pending.value = false;
    }
  }

  function reset(): void {
    centre.value = null;
    way.value = direction;
    depth.value = DEFAULT_DEPTH;
    expanded.value = [];
    graph.value = null;
  }
  // One read per change: `reset()` moves the refs below, and their watcher is the only one that reads.
  watch(base, reset);
  watch([start, way, depth, expanded], () => void load());
  // A view that opens with a start (a deep link) reads at once.
  onMounted(() => void load());

  return {
    graph,
    error,
    pending,
    /** Reads again (a retry, or the first read of a lazy view). */
    load,
    /** The walk was moved away from `base`. */
    moved: computed(() => centre.value !== null),
    /** Re-centres on an artifact node and walks in `to`. */
    recentre(node: ArtifactNode, to: Direction): void {
      depth.value = DEFAULT_DEPTH;
      expanded.value = [];
      way.value = to;
      centre.value = {
        start: "artifact",
        kind: node.kind,
        ref: node.ref,
        ...(node.versionKey === null || node.versionKey === ""
          ? {}
          : { version: node.versionKey }),
      };
    },
    /** Back to the start the owner gave. */
    back(): void {
      reset();
    },
    deeper(): void {
      depth.value = Math.min(MAX_DEPTH, depth.value + DEPTH_STEP);
    },
    canDeeper: computed(() => depth.value < MAX_DEPTH),
    expand(key: string): void {
      if (!expanded.value.includes(key)) {
        expanded.value = [...expanded.value, key].slice(-8);
      }
    },
    collapseAll(): void {
      expanded.value = [];
    },
    expandedCount: computed(() => expanded.value.length),
  };
}
