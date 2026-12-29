import { useMediaQuery, useMounted } from "@vueuse/core";
import { computed } from "vue";
import type { Orientation } from "@/lib/graph-canvas";

/**
 * Phone width (Tailwind `sm`): a graph turns vertical. It only counts once mounted, so the first
 * render equals the one before mount.
 */
export function usePhoneGraph() {
  const mounted = useMounted();
  const query = useMediaQuery("(max-width: 639px)");
  const phone = computed(() => mounted.value && query.value);
  const orientation = computed<Orientation>(() =>
    phone.value ? "vertical" : "horizontal",
  );
  return { phone, orientation };
}
