/**
 * How the nodes and edges of the three graphs look (the run step graph, the lineage and the
 * provenance chain), in one place so they read as one product. A node keeps the plain card of the
 * canvas; its state is a status icon, plus a tinted border for a state that needs attention and a
 * dashed border for one that is unknown. An edge is the data colour, solid when it is declared and
 * dotted when it is only an order.
 */
import type { Component } from "vue";
import type { StateTone } from "@/lib/state-tone";

/** How a node differs from the plain card. */
export type NodeLook = "plain" | "attention" | "failed" | "unclear";

/** Classes of a node card, by look. A failed node and one at the end of a path wear the tint of the run step graph. */
export const NODE_LOOK: Record<NodeLook, string> = {
  plain: "",
  attention: "border-warning bg-warning/5",
  failed: "border-destructive/70 bg-destructive/5",
  unclear: "border-dashed border-muted-foreground/70",
};

/** The label on an edge: bold, a little larger, in the data colour; or in the colour of the state it tells about. */
export const EDGE_LABEL = "font-medium text-primary !text-[13px]";
export const EDGE_LABEL_ATTENTION = "font-medium text-warning !text-[13px]";

/** The dash of a dotted edge: the canvas draws it so and the legend sample matches. */
export const DOTTED_DASH = "2 6";

/** Stroke classes of an edge. The dotted one is drawn dashed by the canvas (`dotted` on the edge). */
export const EDGE_STROKE = {
  data: "stroke-primary/80",
  dotted: "stroke-muted-foreground/70",
  attention: "stroke-warning",
  failed: "stroke-destructive",
} as const;
/** A link the pipeline matched but did not declare: solid colour, dashed longer than the dotted order line. */
export const EDGE_MATCHED = `${EDGE_STROKE.data} [stroke-dasharray:6_4]`;

/** Dash pattern of the legend sample of each kind of line, the same as the line on the canvas. */
export const LEGEND_DASH = {
  solid: undefined,
  matched: "6 4",
  dotted: DOTTED_DASH,
};

/** One entry of a legend: a line sample, or a mini card with the icon of a state. */
export interface LegendItem {
  label: string;
  line?: keyof typeof LEGEND_DASH;
  /** A mini card: the icon of the state, and for an item the icon of its kind after it. */
  state?: {
    icon: Component;
    tone: StateTone;
    look: NodeLook;
    kind?: Component;
  };
}
