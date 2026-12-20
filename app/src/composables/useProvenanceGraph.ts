import { useQuery } from "@tanstack/vue-query";
import { ref, computed, watch, type Ref } from "vue";
import { errorMessage } from "@/lib/errors";
import { getProvenanceOptions } from "@/generated/api/@tanstack/vue-query.gen";
import type {
  AnalyticsArtifactNodeBody as ArtifactNode,
  AnalyticsProvenanceGraph as ProvenanceGraph,
} from "@/generated/api/types.gen";

/** Where a walk starts (the query of `GET .../provenance` without direction, depth and expand). */
export type ProvenanceStart =
  | { start: "item"; turn: string; call: string; rank: number }
  | { start: "artifact"; kind: string; ref: string; version?: string };

/** What names the item whose chain a panel or a sheet shows (the props of `ProvenanceChain` and `ProvenanceSheet`). */
export interface ProvenanceItemProps {
  environmentId: string;
  /** The item a turn received: its turn, the `span_ref` of the tool call that delivered it and its rank in it. */
  turnRef?: string;
  call?: string;
  rank?: number;
  /** Start of the walk when it is not an item of a turn (a record or an artifact version a step or a record page names). Wins over the item. */
  start?: ProvenanceStart;
  /** Visible name of the item, until the graph arrives. */
  name: string;
  turnTo: (turnRef: string) => string;
  runTo: (runRef: string) => string;
}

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

  const start = computed(() => centre.value ?? base.value);

  // One read per change of the walk: the query key holds the start, the direction, the depth and
  // the opened groups, so only the latest request counts.
  const query = useQuery(
    computed(() => {
      const from = start.value;
      return {
        ...getProvenanceOptions({
          path: { environmentId },
          query: {
            ...(from ?? { start: "item" as const }),
            direction: way.value,
            depth: depth.value,
            expand:
              expanded.value.length === 0
                ? undefined
                : expanded.value.join(","),
          },
        }),
        enabled: from !== null,
      };
    }),
  );
  const graph = computed<ProvenanceGraph | null>(
    () => query.data.value ?? null,
  );
  const error = computed<string | null>(() =>
    query.error.value === null
      ? null
      : errorMessage(query.error.value, "Could not load the chain."),
  );

  async function load(): Promise<void> {
    if (start.value !== null) await query.refetch();
  }

  function reset(): void {
    centre.value = null;
    way.value = direction;
    depth.value = DEFAULT_DEPTH;
    expanded.value = [];
  }
  watch(base, reset);

  return {
    graph,
    error,
    pending: query.isFetching,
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
