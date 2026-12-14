import { defineAsyncComponent, defineComponent, h, type Component } from "vue";
import PageSuspense from "@/components/app/PageSuspense.vue";

/** A route component for a page whose setup waits (`await` at the top of `<script setup>`): lazy, inside a `PageSuspense`. */
export function suspended(load: () => Promise<{ default: Component }>) {
  const page = defineAsyncComponent(load);
  return defineComponent({
    name: "SuspendedPage",
    setup: () => () => h(PageSuspense, null, { default: () => h(page) }),
  });
}
