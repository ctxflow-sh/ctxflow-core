<script setup lang="ts">
/** Light/dark toggle. Dark is the brand default (nuxt.config colorMode). */
import { useThemeToggle } from "@/composables/useThemeToggle";
import { Moon, Sun } from "lucide-vue-next";
import { Button } from "@/components/ui/button";

const { isDark, toggle } = useThemeToggle();
</script>

<template>
  <Button
    variant="ghost"
    size="icon-sm"
    data-testid="theme-toggle"
    :aria-label="isDark ? 'Switch to light theme' : 'Switch to dark theme'"
    @click="toggle"
  >
    <Sun v-if="isDark" />
    <Moon v-else />
  </Button>
</template>
