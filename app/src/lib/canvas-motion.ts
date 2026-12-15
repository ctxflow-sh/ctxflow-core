/**
 * Durations of the motion of the graph canvas (`FlowCanvas.vue`), in milliseconds. One set, so a page
 * that animates next to the canvas (a side panel that follows the focused node) keeps its pace.
 * The canvas also exposes them as the CSS variables `--fc-viewport`, `--fc-highlight`, `--fc-appear`
 * and `--fc-hover`. Reduced motion turns every one of them to 0.
 */
export const CANVAS_MOTION = {
  /** Fit, zoom and centre of the viewport. */
  viewport: 200,
  /** A path stands out and the rest dims: opacity, stroke and colour. */
  highlight: 150,
  /** A node that appears: fade and scale in. */
  appear: 140,
  /** Hover and focus feedback of a node or an edge. */
  hover: 90,
} as const;

/** The durations as CSS variables of the canvas root, all 0 when `reduced`. */
export function motionVars(reduced: boolean): Record<string, string> {
  const ms = (n: number): string => `${reduced ? 0 : n}ms`;
  return {
    "--fc-viewport": ms(CANVAS_MOTION.viewport),
    "--fc-highlight": ms(CANVAS_MOTION.highlight),
    "--fc-appear": ms(CANVAS_MOTION.appear),
    "--fc-hover": ms(CANVAS_MOTION.hover),
  };
}
