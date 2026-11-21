<script setup lang="ts">
import CtxflowLogo from "@/components/brand/CtxflowLogo.vue";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";

useHead({ title: "ctxflow" });
</script>

<template>
  <section class="mx-auto flex max-w-3xl flex-col items-start gap-6 py-16">
    <CtxflowLogo :size="72" animated class="drop-glow" />
    <Badge variant="soft">v0.0 · core skeleton</Badge>
    <h1 class="text-5xl font-semibold tracking-[-0.03em]">
      Context, <span class="text-gradient-brand">flowing.</span>
    </h1>
    <p class="max-w-[52ch] text-lg text-muted-foreground">
      What your agents read, what they used and what they did, from source to
      answer.
    </p>
    <div class="flex gap-3">
      <Button as-child size="lg"
        ><NuxtLink to="/ui-kit">Open the UI kit</NuxtLink></Button
      >
      <Button as-child size="lg" variant="outline"
        ><NuxtLink to="/login">Sign in</NuxtLink></Button
      >
    </div>
  </section>
</template>
