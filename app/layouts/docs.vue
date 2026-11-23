<script setup lang="ts">
/** Public shell of the customer guides: no sidebar, no session needed. */
import ThemeToggle from "@/components/app/ThemeToggle.vue";
import CtxflowLockup from "@/components/brand/CtxflowLockup.vue";
import { Button } from "@/components/ui/button";

const session = useSession();
</script>

<template>
  <div class="min-h-screen bg-background">
    <header
      class="flex h-14 items-center gap-4 border-b border-border px-6"
      data-testid="docs-header"
    >
      <NuxtLink
        to="/docs"
        aria-label="ctxflow guides"
        class="flex items-center"
      >
        <CtxflowLockup :size="18" />
      </NuxtLink>
      <span
        class="font-mono text-xs tracking-[0.16em] text-muted-foreground uppercase"
        >Guides</span
      >
      <div class="flex-1" />
      <ThemeToggle />
      <Button as-child size="sm" variant="outline">
        <NuxtLink :to="session ? '/projects' : '/login'">{{
          session ? "Open the app" : "Sign in"
        }}</NuxtLink>
      </Button>
    </header>
    <main class="mx-auto max-w-3xl px-6 py-10">
      <slot />
    </main>
  </div>
</template>
