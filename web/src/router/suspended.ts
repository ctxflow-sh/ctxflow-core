import { defineAsyncComponent, defineComponent, h, type Component } from "vue";
import { useRoute } from "vue-router";
import PageSuspense from "@/components/app/PageSuspense.vue";

/**
 * A route component for a page whose setup waits (`await` at the top of `<script setup>`): lazy,
 * inside a `PageSuspense`, and set up again when the path changes (another trace, another turn).
 */
export function suspended(load: () => Promise<{ default: Component }>) {
  const page = defineAsyncComponent(load);
  return defineComponent({
    name: "SuspendedPage",
    setup() {
      const route = useRoute();
      return () =>
        h(PageSuspense, { key: route.path }, { default: () => h(page) });
    },
  });
}
