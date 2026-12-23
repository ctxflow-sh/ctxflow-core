import { computed } from "vue";
import { useRoute, useRouter, type LocationQueryRaw } from "vue-router";

/** The tabs of the panel under a turn. */
const TURN_PANELS = ["timeline", "lineage", "detail"] as const;
export type TurnPanelName = (typeof TURN_PANELS)[number];

/** The item of a lineage selection: the tool call that delivered it and its rank. */
export interface PickedItem {
  call: string;
  rank: number;
}

/** Query keys that belong to one turn: a new turn starts without them. */
const PER_TURN = ["item", "span", "chunk", "call"] as const;

function text(v: unknown): string | null {
  const first: unknown = Array.isArray(v) ? v[0] : v;
  return typeof first === "string" && first !== "" ? first : null;
}

/** `<call>:<rank>` as the URL writes an item; null when it is not one. */
function parseItem(value: string | null): PickedItem | null {
  if (value === null) return null;
  const at = value.lastIndexOf(":");
  const rank = Number(value.slice(at + 1));
  return at > 0 && Number.isInteger(rank) && rank >= 0
    ? { call: value.slice(0, at), rank }
    : null;
}

/**
 * What is selected on a turn screen, kept in the URL query so the back button and a link restore it:
 * `turn` (a turn ref), `panel` (timeline by default), `item` (`<call>:<rank>`, for the lineage panel) and
 * `span` (a span ref, for the detail panel). Every change is a new history entry.
 */
export function useTurnSelection() {
  const route = useRoute();
  const router = useRouter();
  const turn = computed(() => text(route.query.turn));
  const panel = computed<TurnPanelName>(
    () => TURN_PANELS.find((p) => p === text(route.query.panel)) ?? "timeline",
  );
  const item = computed(() => parseItem(text(route.query.item)));
  const span = computed(() => text(route.query.span));

  /** Merges `patch` into the query; a null value removes the key. */
  function change(patch: Record<string, string | null>): Promise<unknown> {
    const query: LocationQueryRaw = Object.fromEntries(
      Object.entries({ ...route.query, ...patch }).filter(
        ([, v]) => v !== null,
      ),
    );
    return router.push({ query });
  }
  const clear = Object.fromEntries(PER_TURN.map((k) => [k, null]));
  return {
    turn,
    panel,
    item,
    span,
    /** The location of a turn: keeps the panel, drops what belonged to the previous turn. */
    turnLocation: (ref: string) => ({
      query: {
        ...(route.query.view === undefined ? {} : { view: route.query.view }),
        turn: ref,
        ...(route.query.panel === undefined ? {} : { panel: panel.value }),
      },
    }),
    setPanel: (p: string | number) => {
      const next = TURN_PANELS.find((t) => t === p);
      return next === undefined ? undefined : change({ panel: next });
    },
    pickItem: (i: PickedItem) =>
      change({ ...clear, panel: "lineage", item: `${i.call}:${i.rank}` }),
    /** Lets go of the picked item and stays on the same tab. */
    clearItem: () => change({ item: null }),
    pickSpan: (ref: string) => change({ panel: "detail", span: ref }),
    /** Drops the turn (below `md` that goes back to the list of turns). */
    closeTurn: () => change({ ...clear, turn: null, panel: null }),
  };
}
