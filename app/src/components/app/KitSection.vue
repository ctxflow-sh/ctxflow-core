<script setup lang="ts">
/** Section of the UI kit page with the kit's mono eyebrow. */
defineProps<{ title: string }>();
</script>

<template>
  <section class="mt-14">
    <p
      class="mb-4.5 flex items-center gap-2.5 font-mono text-[11px] tracking-[0.18em] text-brand-aqua uppercase before:h-px before:w-4.5 before:bg-brand-aqua before:content-['']"
    >
      {{ title }}
    </p>
    <slot />
  </section>
</template>
