/** Light/dark toggle shared by the context bar button and the user menu. Dark is the brand default. */
export function useThemeToggle() {
  const colorMode = useColorMode();
  const isDark = computed(() => colorMode.value === "dark");

  function toggle(): void {
    colorMode.preference = isDark.value ? "light" : "dark";
  }

  return { isDark, toggle };
}
