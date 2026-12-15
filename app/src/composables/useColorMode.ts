import { computed, watchEffect } from "vue";
import { usePreferredColorScheme, useStorage } from "@vueuse/core";

/** What the user chose: a theme, or the operating system's. Stored under the key of the earlier app version, so a saved theme carries over. */
type ColorPreference = "system" | "light" | "dark";

const preference = useStorage<ColorPreference>("ctxflow-color-mode", "system");
const scheme = usePreferredColorScheme();
/** The theme on screen. Dark is the brand default: it also wins when the system states no preference. */
const resolved = computed<"light" | "dark">(() => {
  if (preference.value === "light" || preference.value === "dark") {
    return preference.value;
  }
  return scheme.value === "light" ? "light" : "dark";
});

/** Puts the theme class on `<html>` and keeps it in step; call once, before the app mounts. */
export function applyColorMode(): void {
  watchEffect(() => {
    const classes = document.documentElement.classList;
    classes.remove("light", "dark");
    classes.add(resolved.value);
  });
}

/** The chosen preference and the theme it resolves to. */
export function useColorMode() {
  return { preference, resolved };
}
