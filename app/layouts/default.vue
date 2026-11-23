<script setup lang="ts">
import AppSidebar from "@/components/app/AppSidebar.vue";
import ThemeToggle from "@/components/app/ThemeToggle.vue";
import { Separator } from "@/components/ui/separator";
import {
  SidebarInset,
  SidebarProvider,
  SidebarTrigger,
} from "@/components/ui/sidebar";

const session = useSession();
const { load: loadRole } = useOrgRole();
// Roles are read after hydration and again whenever the active org changes.
onMounted(loadRole);
watch(() => session.value?.session.activeOrganizationId, loadRole);
</script>

<template>
  <SidebarProvider>
    <AppSidebar />
    <SidebarInset>
      <header
        class="flex h-14 shrink-0 items-center gap-2 border-b border-border px-4"
      >
        <SidebarTrigger data-testid="sidebar-trigger" />
        <Separator
          orientation="vertical"
          class="mr-2 data-[orientation=vertical]:h-4"
        />
        <div class="flex-1" />
        <ThemeToggle />
      </header>
      <main data-testid="app-shell" class="min-w-0 flex-1 p-8">
        <slot />
      </main>
    </SidebarInset>
  </SidebarProvider>
</template>
