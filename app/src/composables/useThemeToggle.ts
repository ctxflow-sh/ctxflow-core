import { computed } from "vue";
import { useColorMode } from "@/composables/useColorMode";

/** Light/dark toggle shared by the context bar button and the user menu. Dark is the brand default. */
export function useThemeToggle() {
  const colorMode = useColorMode();
  const isDark = computed(() => colorMode.resolved.value === "dark");

  function toggle(): void {
    colorMode.preference.value = isDark.value ? "light" : "dark";
  }

  return { isDark, toggle };
}
