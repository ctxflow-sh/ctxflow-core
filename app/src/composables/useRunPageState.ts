import { computed } from "vue";
import { useRoute, useRouter, type LocationQueryRaw } from "vue-router";

/** The tabs of the panel under the graph. */
export const PANEL_TABS = ["data", "executions", "spans"] as const;
export type PanelTab = (typeof PANEL_TABS)[number];

/** An item of the run the reader picked: its path lights the graph. */
export interface PickedItem {
  kind: string;
  ref: string;
  version: string | null;
}

/** The item is the picked one: same kind, ref and version (another version of an item is another pick). */
export function isSamePick(
  picked: PickedItem | null,
  item: { kind: string; ref: string; versionKey: string },
): boolean {
  return (
    picked !== null &&
    picked.kind === item.kind &&
    picked.ref === item.ref &&
    (picked.version ?? "") === item.versionKey
  );
}

/** Query parameters this state owns; `undefined` removes one. */
export type RunStatePatch = Partial<{
  tab: PanelTab | null;
  kind: string | null;
  step: string | null;
  edge: string | null;
  open: string | null;
  item: PickedItem | null;
}>;

/**
 * The state of a pipeline run page that lives in the URL, so a link shares it and a reload keeps it:
 * the panel tab (`tab`), the filters of the items (`kind`, `step`, `edge`), the data edge opened in
 * the graph (`open`) and the picked item (`itemKind`, `itemRef`, `itemVersion`). The `steps` view of
 * the executions tab is the page's own and is left alone.
 */
export function useRunPageState() {
  const route = useRoute();
  const router = useRouter();
  const text = (name: string): string | null => {
    const v = route.query[name];
    const first = Array.isArray(v) ? v[0] : v;
    return typeof first === "string" && first !== "" ? first : null;
  };
  const tab = computed<PanelTab>(
    () => PANEL_TABS.find((t) => t === route.query.tab) ?? "data",
  );
  const item = computed<PickedItem | null>(() => {
    const ref = text("itemRef");
    if (ref === null) return null;
    const kind = route.query.itemKind;
    return {
      kind: typeof kind === "string" ? kind : "",
      ref,
      version: text("itemVersion"),
    };
  });
  const kind = computed(() => text("kind"));
  const step = computed(() => text("step"));
  const edge = computed(() => text("edge"));
  const open = computed(() => text("open"));

  /**
   * The query of the last change that has not landed yet: two changes in the same tick build on each
   * other, not on the URL they both found.
   */
  let pending: LocationQueryRaw | null = null;
  /** Changes the owned parameters and keeps the rest of the query. */
  function patch(change: RunStatePatch): void {
    const next = new Map<string, string | null>();
    if ("tab" in change)
      next.set("tab", change.tab === "data" ? null : (change.tab ?? null));
    if ("kind" in change) next.set("kind", change.kind ?? null);
    if ("step" in change) next.set("step", change.step ?? null);
    if ("edge" in change) next.set("edge", change.edge ?? null);
    if ("open" in change) next.set("open", change.open ?? null);
    if ("item" in change) {
      const picked = change.item ?? null;
      next.set("itemRef", picked?.ref ?? null);
      // An empty kind is a plain value: the parameter stays, empty.
      next.set("itemKind", picked === null ? null : picked.kind);
      next.set("itemVersion", picked?.version ?? null);
    }
    const query: LocationQueryRaw = Object.fromEntries(
      Object.entries(pending ?? route.query).flatMap(([k, v]) => {
        const change = next.get(k);
        return change === null ? [] : [[k, change ?? v]];
      }),
    );
    for (const [k, v] of next) if (v !== null) query[k] = v;
    pending = query;
    void router.replace({ query }).finally(() => {
      if (pending === query) pending = null;
    });
  }
  return { tab, kind, step, edge, open, item, patch };
}
