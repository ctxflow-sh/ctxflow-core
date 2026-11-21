<script setup lang="ts">
/** Light/dark toggle. Dark is the brand default (nuxt.config colorMode). */
import { Moon, Sun } from "lucide-vue-next";
import { Button } from "@/components/ui/button";

const colorMode = useColorMode();

function toggle(): void {
  colorMode.preference = colorMode.value === "dark" ? "light" : "dark";
}
</script>

<template>
  <Button
    variant="ghost"
    size="icon-sm"
    data-testid="theme-toggle"
    :aria-label="
      colorMode.value === 'dark'
        ? 'Switch to light theme'
        : 'Switch to dark theme'
    "
    @click="toggle"
  >
    <Sun v-if="colorMode.value === 'dark'" />
    <Moon v-else />
  </Button>
</template>
