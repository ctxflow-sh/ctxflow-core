<script setup lang="ts">
import "vue-sonner/style.css";
import { toast } from "vue-sonner";
import { Toaster } from "@/components/ui/sonner";
import { TooltipProvider } from "@/components/ui/tooltip";
import { takeFlash } from "@/lib/flash";

onMounted(() => {
  const message = takeFlash();
  if (message !== null) toast.success(message);
});
</script>

<template>
  <TooltipProvider>
    <NuxtLayout>
      <NuxtPage />
    </NuxtLayout>
    <Toaster />
  </TooltipProvider>
</template>
