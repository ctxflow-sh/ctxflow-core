<script setup lang="ts">
/**
 * ctxflow mark — one responsive system.
 *   graph: expressive Graph Flow (frame + flowing X + nodes), use ≥ 32px.
 *   node:  compact Node X, use ≤ 24px (favicon, dense UI).
 *   auto:  picks graph/node from `size`.
 * `tone="mono"` paints with currentColor. `animated` adds the inward info-flow
 * pulses (graph + color only; disabled under prefers-reduced-motion).
 */
import { useMediaQuery } from "@vueuse/core";
import { computed, useId } from "vue";

export type CtxflowLogoVariant = "auto" | "graph" | "node";
export type CtxflowLogoTone = "color" | "mono";

const props = withDefaults(
  defineProps<{
    size?: number;
    variant?: CtxflowLogoVariant;
    tone?: CtxflowLogoTone;
    animated?: boolean;
    title?: string;
  }>(),
  {
    size: 32,
    variant: "auto",
    tone: "color",
    animated: false,
    title: "ctxflow",
  },
);

const uid = useId().replace(/[^a-zA-Z0-9_-]/g, "");
const grad = `cf-grad-${uid}`;
const glow = `cf-glow-${uid}`;
const reduced = useMediaQuery("(prefers-reduced-motion: reduce)");

const kind = computed(() =>
  props.variant === "auto"
    ? props.size >= 32
      ? "graph"
      : "node"
    : props.variant,
);
const isMono = computed(() => props.tone === "mono");
const xPaint = computed(() =>
  isMono.value ? "currentColor" : `url(#${grad})`,
);
const nodePaint = computed(() =>
  isMono.value ? "currentColor" : "var(--brand-aqua, #27d3e0)",
);
const hubPaint = computed(() =>
  isMono.value ? "currentColor" : "var(--brand-aqua-bright, #62e9f2)",
);
const showPulses = computed(
  () =>
    props.animated && kind.value === "graph" && !isMono.value && !reduced.value,
);
const edge = (n: number): string | undefined =>
  showPulses.value ? `cf-edge cf-edge-${n}` : undefined;
</script>

<template>
  <svg
    viewBox="0 0 120 120"
    :width="size"
    :height="size"
    role="img"
    :aria-label="title"
    fill="none"
  >
    <title>{{ title }}</title>
    <defs v-if="!isMono">
      <linearGradient :id="grad" x1="0" y1="0" x2="1" y2="1">
        <stop offset="0" stop-color="#74ecf4" />
        <stop offset="0.55" stop-color="var(--brand-aqua, #27d3e0)" />
        <stop offset="1" stop-color="var(--brand-aqua-deep, #15a6c6)" />
      </linearGradient>
      <filter :id="glow" x="-50%" y="-50%" width="200%" height="200%">
        <feDropShadow
          dx="0"
          dy="0"
          std-deviation="3.5"
          flood-color="var(--brand-aqua, #27d3e0)"
          flood-opacity="0.5"
        />
      </filter>
    </defs>

    <template v-if="kind === 'graph'">
      <!-- thin graph frame: self-erases at small sizes -->
      <g
        :stroke="isMono ? 'currentColor' : 'var(--brand-aqua, #27d3e0)'"
        stroke-width="2.5"
        stroke-opacity="0.34"
        stroke-linecap="round"
        fill="none"
      >
        <line :class="edge(1)" x1="28" y1="28" x2="92" y2="28" />
        <line :class="edge(2)" x1="92" y1="28" x2="92" y2="92" />
        <line :class="edge(3)" x1="92" y1="92" x2="28" y2="92" />
        <line :class="edge(4)" x1="28" y1="92" x2="28" y2="28" />
      </g>
      <!-- flow channels -->
      <g :stroke="xPaint" stroke-width="9" stroke-linecap="round">
        <line x1="28" y1="28" x2="92" y2="92" />
        <line x1="92" y1="28" x2="28" y2="92" />
      </g>
      <!-- nodes -->
      <g :fill="nodePaint">
        <circle cx="28" cy="28" r="7" />
        <circle cx="92" cy="28" r="7" />
        <circle cx="28" cy="92" r="7" />
        <circle cx="92" cy="92" r="7" />
        <circle cx="44" cy="44" r="4" />
        <circle cx="76" cy="44" r="4" />
        <circle cx="44" cy="76" r="4" />
        <circle cx="76" cy="76" r="4" />
      </g>
      <!-- context hub -->
      <circle
        :class="showPulses ? 'cf-hub' : undefined"
        cx="60"
        cy="60"
        r="11"
        :fill="hubPaint"
      />
      <template v-if="showPulses">
        <!-- X channels converge to the context hub -->
        <g fill="var(--brand-aqua-bright, #62e9f2)" :filter="`url(#${glow})`">
          <circle class="cf-dot cf-dot-tl" cx="28" cy="28" r="3" />
          <circle class="cf-dot cf-dot-tr" cx="92" cy="28" r="3" />
          <circle class="cf-dot cf-dot-br" cx="92" cy="92" r="3" />
          <circle class="cf-dot cf-dot-bl" cx="28" cy="92" r="3" />
        </g>
        <!-- dots circulate the outer frame (2 clockwise, 2 counter-clockwise) -->
        <g fill="var(--brand-aqua-bright, #62e9f2)">
          <circle class="cf-orbit cf-orbit-cw" cx="28" cy="28" r="2.4" />
          <circle class="cf-orbit cf-orbit-cw2" cx="28" cy="28" r="2.4" />
          <circle class="cf-orbit cf-orbit-ccw" cx="28" cy="28" r="2.4" />
          <circle class="cf-orbit cf-orbit-ccw2" cx="28" cy="28" r="2.4" />
        </g>
      </template>
    </template>

    <template v-else>
      <!-- compact Node X -->
      <g :stroke="xPaint" stroke-width="12" stroke-linecap="round">
        <line x1="28" y1="28" x2="92" y2="92" />
        <line x1="92" y1="28" x2="28" y2="92" />
      </g>
      <g :fill="nodePaint">
        <circle cx="28" cy="28" r="9" />
        <circle cx="92" cy="28" r="9" />
        <circle cx="28" cy="92" r="9" />
        <circle cx="92" cy="92" r="9" />
      </g>
      <circle cx="60" cy="60" r="13" :fill="hubPaint" />
    </template>
  </svg>
</template>

<style>
/* Pure CSS animation (transform/opacity only, GPU-composited). */
.cf-edge {
  animation: cf-edge 3s ease-in-out infinite;
}
.cf-edge-2 {
  animation-delay: 0.75s;
}
.cf-edge-3 {
  animation-delay: 1.5s;
}
.cf-edge-4 {
  animation-delay: 2.25s;
}
@keyframes cf-edge {
  0%,
  100% {
    stroke-opacity: 0.34;
  }
  50% {
    stroke-opacity: 0.7;
  }
}
.cf-hub {
  transform-box: fill-box;
  transform-origin: center;
  animation: cf-hub 2s ease-in-out infinite;
}
@keyframes cf-hub {
  0%,
  100% {
    transform: scale(1);
    opacity: 1;
  }
  50% {
    transform: scale(1.18);
    opacity: 0.8;
  }
}
.cf-dot {
  opacity: 0;
}
.cf-dot-tl {
  animation: cf-dot-tl 1.8s ease-in-out infinite;
}
.cf-dot-tr {
  animation: cf-dot-tr 1.8s ease-in-out infinite 0.45s;
}
.cf-dot-br {
  animation: cf-dot-br 1.8s ease-in-out infinite 0.9s;
}
.cf-dot-bl {
  animation: cf-dot-bl 1.8s ease-in-out infinite 1.35s;
}
@keyframes cf-dot-tl {
  0% {
    transform: translate(0, 0);
    opacity: 0;
  }
  12%,
  85% {
    opacity: 1;
  }
  100% {
    transform: translate(32px, 32px);
    opacity: 0;
  }
}
@keyframes cf-dot-tr {
  0% {
    transform: translate(0, 0);
    opacity: 0;
  }
  12%,
  85% {
    opacity: 1;
  }
  100% {
    transform: translate(-32px, 32px);
    opacity: 0;
  }
}
@keyframes cf-dot-br {
  0% {
    transform: translate(0, 0);
    opacity: 0;
  }
  12%,
  85% {
    opacity: 1;
  }
  100% {
    transform: translate(-32px, -32px);
    opacity: 0;
  }
}
@keyframes cf-dot-bl {
  0% {
    transform: translate(0, 0);
    opacity: 0;
  }
  12%,
  85% {
    opacity: 1;
  }
  100% {
    transform: translate(32px, -32px);
    opacity: 0;
  }
}
.cf-orbit {
  opacity: 0;
}
.cf-orbit-cw {
  animation: cf-orbit-cw 5s linear infinite;
}
.cf-orbit-cw2 {
  animation: cf-orbit-cw 5s linear infinite 2.5s;
}
.cf-orbit-ccw {
  animation: cf-orbit-ccw 5s linear infinite 1.2s;
}
.cf-orbit-ccw2 {
  animation: cf-orbit-ccw 5s linear infinite 3.7s;
}
@keyframes cf-orbit-cw {
  0% {
    transform: translate(0, 0);
    opacity: 1;
  }
  25% {
    transform: translate(64px, 0);
  }
  50% {
    transform: translate(64px, 64px);
  }
  75% {
    transform: translate(0, 64px);
  }
  100% {
    transform: translate(0, 0);
  }
}
@keyframes cf-orbit-ccw {
  0% {
    transform: translate(0, 0);
    opacity: 1;
  }
  25% {
    transform: translate(0, 64px);
  }
  50% {
    transform: translate(64px, 64px);
  }
  75% {
    transform: translate(64px, 0);
  }
  100% {
    transform: translate(0, 0);
  }
}
@media (prefers-reduced-motion: reduce) {
  .cf-edge,
  .cf-hub,
  .cf-dot,
  .cf-orbit {
    animation: none !important;
  }
}
</style>
