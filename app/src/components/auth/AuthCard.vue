<script setup lang="ts">
/** The card of the auth pages: the lockup, an optional line under it, then the content. */
import CtxflowLockup from "@/components/brand/CtxflowLockup.vue";
</script>

<template>
  <div
    class="w-full max-w-sm rounded-xl border border-border bg-card p-8 shadow-[0_18px_48px_rgba(0,0,0,.55)]"
  >
    <div class="mb-8 flex flex-col items-center gap-4">
      <CtxflowLockup :size="22" />
      <slot name="lead" />
    </div>
    <slot />
  </div>
</template>
